import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'transport.dart';

/// A daemon at an address its proxy publishes: every request goes to [base]
/// over HTTPS, the way a browser on the same network reaches it (native apps
/// D1).
///
/// It is the browser transport's counterpart for a native build, and it holds
/// the same two promises: the operator's proxy admits the app — here by the
/// network it is on, there by a page's session — so nothing here carries a
/// credential, and nothing here keeps a cookie (D2). What differs is that
/// nothing signs the app in: a proxy whose session is gone answers with a
/// redirect to its sign-in page, which this app can neither show nor follow,
/// so that answer is [SignInRequired] — the same terminal refusal a browser
/// reads its redirect as.
Transport httpsTransport(Uri base) => _HttpsTransport(base);

/// Whether [status] is a redirect.
bool _isRedirect(int status) =>
    status == HttpStatus.movedPermanently ||
    status == HttpStatus.found ||
    status == HttpStatus.seeOther ||
    status == HttpStatus.temporaryRedirect ||
    status == HttpStatus.permanentRedirect;

class _HttpsTransport implements Transport {
  _HttpsTransport(this.base);

  /// The address every request goes to: the daemon's published `web_url`, with
  /// whatever path the proxy mounts it under (a base of `https://box/marshal`
  /// reaches `/api/daemon` at `https://box/marshal/api/daemon`).
  final Uri base;

  /// A client of this transport's own. It keeps no cookies, because dart:io
  /// keeps none unless a request is handed one, and this file never is: the
  /// app holds no session to replay (D2).
  HttpClient _client() => HttpClient();

  /// The address one request goes to: the base's own path in front of the
  /// route, so a proxy's mount point is kept.
  Uri _uri(Request request) {
    final prefix = base.path.replaceFirst(RegExp(r'/+$'), '');
    return base.replace(
      path: '$prefix${request.path}',
      queryParameters: request.query.isEmpty ? null : request.query,
    );
  }

  /// Opens the request and answers its response, before the body is read.
  Future<HttpClientResponse> _open(HttpClient client, Request request) async {
    try {
      final httpRequest = await client.openUrl(request.method, _uri(request));
      // A proxy answers a session it no longer holds with a redirect to its
      // sign-in page. Following it would fetch that page and read it as the
      // daemon's answer, which this app cannot show and cannot use (D2), so it
      // is not followed: the 3xx comes back and [_check] reads it.
      httpRequest.followRedirects = false;
      // Every route this client reaches answers JSON. A browser's fetch says
      // `*/*` because that is its default rather than a choice; asking for
      // JSON says what is wanted, and a proxy that would rather send HTML says
      // so in its answer.
      httpRequest.headers.set(HttpHeaders.acceptHeader, 'application/json');
      for (final MapEntry(:key, :value) in request.headers.entries) {
        httpRequest.headers.set(key, value);
      }
      if (request.body != null) {
        httpRequest.headers.contentType = ContentType.json;
        // The route's own headers come back after the content type, as the
        // unix transport sets them: a conditional write's If-Match must
        // survive a body being written.
        for (final MapEntry(:key, :value) in request.headers.entries) {
          httpRequest.headers.set(key, value);
        }
        httpRequest.write(jsonEncode(request.body));
      }
      return await httpRequest.close();
    } on HandshakeException catch (error) {
      // The address answered, but its certificate is not one this device
      // accepts. Nothing was read, so this is nothing answering — and not a
      // sign-out, which no retry clears.
      throw CertificateProblem(error.message, error);
    } on TlsException catch (error) {
      throw CertificateProblem(error.message, error);
    } on SocketException catch (error) {
      // The address is not there, refused the connection, or the network
      // dropped it: no daemon answered.
      throw BridgeUnreachable(error);
    } on HttpException catch (error) {
      // The connection was made and the exchange failed before a whole answer
      // arrived — a response cut off mid-header, or one the engine could not
      // read. Nothing usable answered, so it is the same failure a refused
      // connection is, and never the engine's own words.
      throw BridgeUnreachable(error);
    }
  }

  /// Reads an answer's whole body.
  ///
  /// A connection that drops after the headers rejects the read, and that is
  /// an answer that never finished arriving: the same [BridgeUnreachable] a
  /// request that got no headers is, as the browser transport's `_text` says
  /// of a body it could not read. Without this the engine's own words would
  /// escape — a `SocketException` or `HttpException` no model knows how to
  /// word, reaching a reader through a form's generic handler.
  Future<String> _body(HttpClientResponse response) async {
    try {
      return await response.transform(utf8.decoder).join();
    } catch (error) {
      throw BridgeUnreachable(error);
    }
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
    final status = response.statusCode;
    if (status >= 200 && status < 300 || status == HttpStatus.notModified) {
      return;
    }
    if (_isRedirect(status)) {
      // Where the proxy wanted to send the app. It is kept in the failure's
      // words so a reader can see which page asked to sign them in, and never
      // followed (D2).
      final location = response.headers.value(HttpHeaders.locationHeader);
      throw SignInRequired(
        location: location == null ? null : Uri.tryParse(location),
      );
    }
    final body = await _body(response);
    throw bridgeFailure(status, body);
  }

  /// Reads a whole answer. A picture's bytes are latin1-decoded into
  /// [Response.body] so a binary answer survives the String the transport
  /// contract carries; every text route keeps UTF-8.
  Future<Response> _read(HttpClientResponse response) async {
    await _check(response);
    final headers = _headers(response);
    if (!(headers['content-type'] ?? '').startsWith('image/')) {
      return Response(
        status: response.statusCode,
        headers: headers,
        body: await _body(response),
      );
    }
    try {
      final bytes = await response.fold<List<int>>(
        <int>[],
        (all, chunk) => all..addAll(chunk),
      );
      return Response(
        status: response.statusCode,
        headers: headers,
        body: latin1.decode(bytes),
      );
    } catch (error) {
      throw BridgeUnreachable(error);
    }
  }

  /// Reads an answer one line at a time, as its bytes arrive.
  Stream<String> _readLines(HttpClientResponse response) async* {
    await _check(response);
    yield* response.transform(utf8.decoder).transform(const LineSplitter());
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
