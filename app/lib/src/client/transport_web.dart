import 'dart:async';
import 'dart:convert';
import 'dart:js_interop';

import 'package:web/web.dart' as web;

import 'line_decoder.dart';
import 'transport.dart';

/// The browser transport: same-origin requests to the daemon that served the
/// page, through the operator's proxy.
///
/// It is the app's only way to a daemon in a browser: there is no unix socket
/// there, and a server origin is not reachable from a page the same way.
///
/// The page holds no credential (one-daemon D13): the proxy in front of the
/// daemon is what admits the browser, so nothing here sets an `Authorization`.
/// Most proxies answer an expired session with a redirect rather than a 401,
/// and that redirect is a sign-out all the same: it is never followed to a
/// login page on another origin, so a page that has been signed out reads
/// [Unauthorized] here instead of quietly rendering someone else's login page.
class WebTransport implements Transport {
  WebTransport({this.base});

  /// The origin requests go to. Null is this page's own, which is what the
  /// browser build uses; a test names one.
  final Uri? base;

  /// What a proxy's redirect says: the words a refused request carries when no
  /// daemon answered it.
  static const signedOut = 'signed out: reload to sign in again';

  @override
  Future<Response> send(Request request) async {
    final response = await _fetch(request);
    await _check(response);
    final type = response.headers.get('content-type');
    // A picture's bytes are latin1-decoded into Response.body so a binary
    // answer survives the String the transport contract carries.
    final body = (type ?? '').startsWith('image/')
        ? await _binary(response)
        : await _text(response);
    // The ETag is what a conditional write names back, so a route that answers
    // one has to reach the client: a settings save re-reads on the value that
    // won (web/bridge/projects.go).
    final etag = response.headers.get('etag');
    return Response(
      status: response.status,
      headers: {'content-type': ?type, 'etag': ?etag},
      body: body,
    );
  }

  @override
  Stream<String> lines(Request request) {
    // Owned rather than `async*`: cancelling the subscription aborts the fetch
    // underneath a read still parked on a quiet stream. An `async*` body only
    // runs its `finally` when it next resumes — on the daemon's next line — so
    // `stop()` could leave a browser request open indefinitely (F1 decision 7).
    final abort = web.AbortController();
    web.ReadableStreamDefaultReader? reader;
    var cancelled = false;
    var released = false;
    late final StreamController<String> controller;

    void abortRead() {
      // Aborting is what rejects a pending `read`; cancel and release the
      // reader once, from either cancel or the pump's own teardown.
      abort.abort();
      final current = reader;
      if (current != null && !released) {
        released = true;
        current.cancel().toDart.ignore();
        current.releaseLock();
      }
    }

    // The request's own cancellation token ends a read parked on a quiet
    // stream when its owner (EventStream's stop or watchdog) completes it.
    if (request.cancelled != null) {
      unawaited(
        request.cancelled!.then((_) {
          cancelled = true;
          abortRead();
        }, onError: (Object _) {}),
      );
    }

    Future<void> pump() async {
      try {
        final response = await _fetch(request, signal: abort.signal);
        await _check(response);
        final body = response.body;
        if (body == null || cancelled) return;

        final current = body.getReader() as web.ReadableStreamDefaultReader;
        reader = current;
        // The decoder spans chunks: a chunk boundary can fall inside a
        // character's UTF-8 bytes, and decoding each chunk on its own would
        // throw on the split character and kill the stream.
        final decoder = LineDecoder();
        while (true) {
          final result = await current.read().toDart;
          if (cancelled || controller.isClosed) return;
          if (result.done) break;
          final value = result.value;
          if (value == null) continue;
          for (final line in decoder.add((value as JSUint8Array).toDart)) {
            if (cancelled || controller.isClosed) return;
            controller.add(line);
          }
        }
        // A last line the body did not terminate is still a line.
        if (cancelled || controller.isClosed) return;
        for (final line in decoder.close()) {
          if (cancelled || controller.isClosed) return;
          controller.add(line);
        }
      } catch (error, stack) {
        // A failure caused by our own cancel is what the cancel asked for; it
        // has no reader left to reach. A real failure reaches the stream.
        if (cancelled || controller.isClosed) return;
        controller.addError(error, stack);
      } finally {
        abortRead();
        if (!controller.isClosed) await controller.close();
      }
    }

    controller = StreamController<String>(
      onListen: () => unawaited(pump()),
      onCancel: () {
        // Cancel takes the connection with it at once rather than waiting for
        // the next line to wake the pump. The pump's `finally` then closes the
        // controller; abortRead is guarded so either order is safe.
        cancelled = true;
        abortRead();
      },
    );
    return controller.stream;
  }

  /// Sends the request and answers the response, before its body is read.
  ///
  /// [signal] is what makes the request abortable: a stream that is stopped
  /// ends the request itself rather than waiting for the bridge to time it out.
  Future<web.Response> _fetch(
    Request request, {
    web.AbortSignal? signal,
  }) async {
    final headers = web.Headers();
    // The route's own headers: a conditional write names If-Match here.
    for (final MapEntry(:key, :value) in request.headers.entries) {
      headers.set(key, value);
    }
    final init = web.RequestInit(
      method: request.method,
      headers: headers,
      // A proxy answers an expired session with a redirect to its login page.
      // Following it would fetch that page, on another origin, and read it as
      // the answer: a manual redirect stops here and reads as a sign-out.
      redirect: 'manual',
      signal: signal,
    );
    if (signal != null) init.signal = signal;
    if (request.body != null) {
      headers.set('Content-Type', 'application/json');
      init.body = jsonEncode(request.body).toJS;
    }
    try {
      return await web.window.fetch(_url(request).toJS, init).toDart;
    } catch (error) {
      // An attempt its owner aborted is the owner's own business: the abort
      // error is left as it is. Any other rejection is a request that got no
      // answer — the browser says only "Failed to fetch" for a dropped
      // connection, a refused one, a timeout or a blocked request, and none of
      // those is a reply from a daemon.
      if (signal?.aborted ?? false) rethrow;
      throw BridgeUnreachable(error);
    }
  }

  /// Reads a whole body. A connection that drops after the headers rejects
  /// the read, and that is an answer that never finished arriving: the same
  /// [BridgeUnreachable] a request that got no headers is.
  Future<String> _text(web.Response response) async {
    try {
      return (await response.text().toDart).toDart;
    } catch (error) {
      throw BridgeUnreachable(error);
    }
  }

  /// Reads a binary answer's bytes, latin1-decoded so they fit the String the
  /// transport contract carries.
  Future<String> _binary(web.Response response) async {
    try {
      final view = await response.bytes().toDart;
      return latin1.decode(view.toDart);
    } catch (error) {
      throw BridgeUnreachable(error);
    }
  }

  /// Fails a non-2xx answer, with the daemon's own words when it sent some.
  Future<void> _check(web.Response response) async {
    // A 304 answers a request that named a validator itself: the caller's copy
    // is current, which is not a failure. (A request that names none is
    // revalidated by the browser's own cache, and its script never sees one.)
    if (response.ok || response.status == 304) return;
    // A manual redirect is opaque: its status is 0 and its body cannot be
    // read, so the words are this transport's own. It is the 401 path all the
    // same — nothing a retry does clears it (one-daemon D13).
    if (response.type == 'opaqueredirect') {
      throw bridgeFailure(401, signedOut);
    }
    final body = await _text(response);
    throw bridgeFailure(response.status, body);
  }

  /// The URL one request goes to: the page's own origin unless a base is set.
  String _url(Request request) {
    final query = request.query.isEmpty
        ? ''
        : '?${Uri(queryParameters: request.query).query}';
    final origin = base;
    if (origin == null) return '${request.path}$query';
    final prefix = origin.toString().replaceFirst(RegExp(r'/$'), '');
    return '$prefix${request.path}$query';
  }
}
