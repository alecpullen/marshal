@TestOn('browser')
library;

import 'dart:async';
import 'dart:js_interop';
import 'dart:js_interop_unsafe';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/client/transport_web.dart';
import 'package:web/web.dart' as web;

/// The browser transport, run in Chrome: requests go to the origin it names,
/// the route's own headers survive, there is no credential to send, a 401 is
/// terminal and a proxy's redirect is a sign-out (one-daemon D13).
///
/// `fetch` is replaced for duration of each test, so a test never needs a
/// bridge: it records the request the transport made and answers what the
/// test scripted.
void main() {
  /// The origin the tests name: a page of its own never served these tests.
  final base = Uri.parse('http://127.0.0.1:7700');

  setUp(() {
    calls.clear();
    status = 200;
    body = '{}';
    pending = PendingMode.none;
    bodyReads = 0;
    installFakeFetch();
  });

  tearDown(restoreFetch);

  test('a conditional write names If-Match, and no Credential', () async {
    // The route's headers are the transport's own: a conditional write names
    // If-Match and nothing else, because the page holds no credential — the
    // operator's proxy admits it (one-daemon D13).
    await WebTransport(base: base).send(
      const Request(
        method: 'PUT',
        path: '/api/projects/settings',
        query: {'root': '/home/u/alpha'},
        body: {'workspace': 'alpha'},
        headers: {'If-Match': '"0123"'},
      ),
    );

    final call = calls.single;
    expect(call.ifMatch, '"0123"');
    expect(
      call.contentType,
      'application/json',
      reason: 'a request with a body is JSON: the daemon answers 415 otherwise',
    );
    expect(
      call.body,
      '{"workspace":"alpha"}',
      reason: 'the body is sent encoded, as the route reads it',
    );
    expect(
      call.authorization,
      isNull,
      reason: 'the page sends no Authorization (one-daemon D13)',
    );
    expect(
      call.redirect,
      'manual',
      reason: 'a proxy\'s redirect is never followed to its login page',
    );
    expect(
      call.url,
      'http://127.0.0.1:7700/api/projects/settings?root=%2Fhome%2Fu%2Falpha',
    );
  });

  test('401 is Unauthorized', () async {
    status = 401;
    body = 'the proxy refused the request';

    await expectLater(
      WebTransport(base: base).send(const Request(path: '/api/agents')),
      throwsA(isA<Unauthorized>()),
    );
  });

  test('a redirect is a sign-out', () async {
    // Most proxies answer an expired session with a redirect to their login
    // page, not a 401 (one-daemon D13). A manual redirect is opaque — status
    // 0, no readable body — so it is read off its type, and it fails the
    // request exactly as a 401 does. Cancellation is not involved: the signal
    // is absent from a buffered send and from a stream with nothing to stop.
    status = 302;
    body = '';

    await expectLater(
      WebTransport(base: base).send(const Request(path: '/api/agents')),
      throwsA(
        isA<Unauthorized>().having(
          (failure) => failure.message,
          'message',
          'signed out: reload to sign in again',
        ),
      ),
    );
    await expectLater(
      WebTransport(
        base: base,
      ).lines(const Request(path: '/api/events', query: {'stream': 'fleet'})),
      emitsError(isA<Unauthorized>()),
    );
    expect(calls[1].signal, isNull);
  });

  test('a fetch the browser rejects is an unreachable bridge', () async {
    pending = PendingMode.rejected;
    await expectLater(
      WebTransport(base: base).send(const Request(path: '/api/factory/items')),
      throwsA(isA<BridgeUnreachable>()),
    );
    await expectLater(
      WebTransport(base: base).lines(const Request(path: '/api/events')),
      emitsError(isA<BridgeUnreachable>()),
    );
  });

  test('cancellation aborts a fetch before a response starts', () async {
    // The fetch promise stays pending until the controller aborts it: this is
    // the silent-connect case, where no headers ever arrive.
    pending = PendingMode.headers;
    final cancelled = Completer<void>();
    final ended = Completer<void>();
    final errors = <Object>[];
    final sub = WebTransport(base: base)
        .lines(Request(path: '/api/events', cancelled: cancelled.future))
        .listen(
          (_) {},
          onError: (Object error, StackTrace _) {
            errors.add(error);
            if (!ended.isCompleted) ended.complete();
          },
        );
    addTearDown(sub.cancel);

    await _waitFor(() => calls.isNotEmpty);
    final signal = calls.single.signal;
    expect(signal, isNotNull);
    expect(signal!.aborted, isFalse);

    cancelled.complete();
    await ended.future.timeout(const Duration(seconds: 5));
    expect(errors, hasLength(1));
    expect(signal.aborted, isTrue);
  });

  test('cancellation aborts a pending body read after headers', () async {
    pending = PendingMode.body;
    final cancelled = Completer<void>();
    final ended = Completer<void>();
    final sub = WebTransport(base: base)
        .lines(Request(path: '/api/events', cancelled: cancelled.future))
        .listen(
          (_) {},
          onError: (Object _, StackTrace _) {
            if (!ended.isCompleted) ended.complete();
          },
        );
    addTearDown(sub.cancel);

    // The fake response has arrived; its reader's read is the pending work.
    await _waitFor(() => calls.length == 1 && bodyReads > 0);
    final signal = calls.single.signal;
    expect(signal, isNotNull);
    expect(signal!.aborted, isFalse);

    cancelled.complete();
    await ended.future.timeout(const Duration(seconds: 5));
    expect(signal.aborted, isTrue);
  });

  test('two attempts get separate abort signals', () async {
    pending = PendingMode.headers;
    final first = Completer<void>();
    final second = Completer<void>();
    final firstEnded = Completer<void>();
    final secondEnded = Completer<void>();
    final sub1 = WebTransport(base: base)
        .lines(Request(path: '/api/events', cancelled: first.future))
        .listen(
          (_) {},
          onError: (Object _, StackTrace _) {
            if (!firstEnded.isCompleted) firstEnded.complete();
          },
        );
    final sub2 = WebTransport(base: base)
        .lines(Request(path: '/api/events', cancelled: second.future))
        .listen(
          (_) {},
          onError: (Object _, StackTrace _) {
            if (!secondEnded.isCompleted) secondEnded.complete();
          },
        );
    addTearDown(sub1.cancel);
    addTearDown(sub2.cancel);

    await _waitFor(() => calls.length == 2);
    expect(calls[0].signal, isNotNull);
    expect(calls[1].signal, isNotNull);
    expect(
      identical(calls[0].signal, calls[1].signal),
      isFalse,
      reason: 'each attempt has its own controller',
    );

    first.complete();
    second.complete();
    await Future.wait([
      firstEnded.future.timeout(const Duration(seconds: 5)),
      secondEnded.future.timeout(const Duration(seconds: 5)),
    ]);
    expect(calls[0].signal!.aborted, isTrue);
    expect(calls[1].signal!.aborted, isTrue);
  });
}

/// One request the fake fetch received.
class FakeCall {
  FakeCall({
    required this.url,
    required this.authorization,
    this.ifMatch,
    this.contentType,
    this.redirect,
    this.body,
    this.signal,
  });

  final String url;
  final String? authorization;

  /// The `If-Match` the route named, when it named one.
  final String? ifMatch;

  /// The `Content-Type` the transport set, when the request had a body.
  final String? contentType;

  /// The redirect mode the transport asked for.
  final String? redirect;
  final String? body;

  /// The abort signal this attempt's fetch was given.
  final web.AbortSignal? signal;
}

/// The requests the fake fetch received, oldest first.
final calls = <FakeCall>[];

/// The status and body the next answered request carries.
int status = 200;
String body = '{}';

/// What the fake fetch is holding back, if anything.
PendingMode pending = PendingMode.none;

/// How many times a fake pending reader was asked for bytes.
int bodyReads = 0;

enum PendingMode { none, headers, body, rejected }

JSAny? _originalFetch;

/// Replaces the page's fetch with one that records and answers.
void installFakeFetch() {
  _originalFetch = _globalThis['fetch'];
  _globalThis.setProperty('fetch'.toJS, _fakeFetch.toJS);
}

/// Puts the page's own fetch back.
void restoreFetch() {
  final original = _originalFetch;
  if (original != null) {
    _globalThis.setProperty('fetch'.toJS, original);
  }
}

@JS('globalThis')
external JSObject get _globalThis;

/// Answers one fetch call from [status] and [body], recording the request.
JSPromise<JSAny> _fakeFetch(JSString input, [JSAny? init]) {
  final request = init as web.RequestInit?;
  final headers = request?.headers as web.Headers?;
  final requestBody = request?.body;
  final signal = request?.signal;
  calls.add(
    FakeCall(
      url: input.toDart,
      authorization: headers?.get('authorization'),
      ifMatch: headers?.get('if-match'),
      contentType: headers?.get('content-type'),
      redirect: request?.redirect,
      body: requestBody == null ? null : (requestBody as JSString).toDart,
      signal: signal,
    ),
  );
  if (pending == PendingMode.headers && signal != null) {
    return _pendingFetch(signal);
  }
  if (pending == PendingMode.rejected) {
    // What a browser does when the connection drops or is refused: the promise
    // rejects with a bare TypeError and no response ever exists.
    return Future<JSAny>.error('TypeError: Failed to fetch').toJS;
  }
  // A redirect answered to `redirect: 'manual'` is an opaque redirect in the
  // browser: status 0, type `opaqueredirect`, and no body to read. The fake
  // answers exactly that for every 3xx, so the transport is tested against
  // what a proxy's redirect really looks like.
  JSAny answer = status >= 300 && status < 400
      ? _opaqueRedirect()
      : web.Response(body.toJS, web.ResponseInit(status: status));
  if (pending == PendingMode.body && signal != null) {
    answer = _pendingBodyResponse(signal);
  }
  final promise = (_globalThis['Promise'] as JSObject).callMethod<JSObject>(
    'resolve'.toJS,
    answer,
  );
  return promise as JSPromise<JSAny>;
}

/// A fetch that carries no answer and rejects only when [signal] aborts.
JSPromise<JSAny> _pendingFetch(web.AbortSignal signal) {
  final completer = Completer<JSAny>();
  signal.addEventListener(
    'abort',
    ((web.Event _) {
      if (!completer.isCompleted) completer.completeError('aborted');
    }).toJS,
  );
  return completer.future.toJS;
}

/// A response whose body read stays pending until [signal] aborts.
JSObject _pendingBodyResponse(web.AbortSignal signal) {
  final reader = JSObject();
  reader.setProperty(
    'read'.toJS,
    (() {
      bodyReads++;
      final completer = Completer<JSAny>();
      signal.addEventListener(
        'abort',
        ((web.Event _) {
          if (!completer.isCompleted) completer.completeError('aborted');
        }).toJS,
      );
      return completer.future.toJS;
    }).toJS,
  );
  reader.setProperty('releaseLock'.toJS, (() {}).toJS);

  final body = JSObject();
  body.setProperty('getReader'.toJS, (() => reader).toJS);

  final response = JSObject();
  response.setProperty('ok'.toJS, true.toJS);
  response.setProperty('status'.toJS, 200.toJS);
  response.setProperty('type'.toJS, 'default'.toJS);
  response.setProperty('body'.toJS, body);
  response.setProperty('headers'.toJS, web.Headers());
  return response;
}

/// The response a browser hands to a `redirect: 'manual'` fetch.
JSObject _opaqueRedirect() {
  final response = JSObject();
  response.setProperty('type'.toJS, 'opaqueredirect'.toJS);
  response.setProperty('ok'.toJS, false.toJS);
  response.setProperty('status'.toJS, 0.toJS);
  response.setProperty('statusText'.toJS, ''.toJS);
  response.setProperty('url'.toJS, ''.toJS);
  response.setProperty('redirected'.toJS, false.toJS);
  response.setProperty('body'.toJS, null);
  response.setProperty('headers'.toJS, web.Headers());
  return response;
}

/// Waits for a state the fixture's JS callbacks set without a pump.
Future<void> _waitFor(bool Function() ready) async {
  for (var i = 0; i < 200; i++) {
    if (ready()) return;
    await Future<void>.delayed(const Duration(milliseconds: 10));
  }
  fail('fixture never became ready');
}
