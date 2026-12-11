import 'dart:async';
import 'dart:convert';

import 'package:marshal_app/src/client/transport.dart';

/// A transport a test scripts in memory: each `METHOD path` answers what it
/// was told to, fails with a status, or waits until the test lets it go.
///
/// It is for tests that must see a request in flight, or refused, from the
/// screen a person is looking at; routes it was not told about answer 404, so a
/// request the test did not expect fails loudly instead of reading as empty.
class ScriptedTransport implements Transport {
  final _answers = <String, Response Function(Request)>{};
  final _held = <String, Completer<void>>{};

  /// Every request sent, oldest first.
  final requests = <Request>[];

  static String _key(String method, String path) => '$method $path';

  /// Answers `METHOD path` with [body] as JSON.
  void reply(String method, String path, Object? body, {int status = 200}) {
    _answers[_key(method, path)] = (_) => Response(
      status: status,
      headers: const {'content-type': 'application/json'},
      body: jsonEncode(body),
    );
  }

  /// Refuses `METHOD path` with [status] and [message], as a bridge does.
  void refuse(String method, String path, int status, String message) {
    _answers[_key(method, path)] = (_) => Response(
      status: status,
      headers: const {'content-type': 'application/json'},
      body: jsonEncode({'error': message}),
    );
  }

  /// Holds `METHOD path` until [release] is called for it: the request is in
  /// flight and the person is looking at the screen while it is.
  void hold(String method, String path) {
    _held[_key(method, path)] = Completer<void>();
  }

  /// Lets a held `METHOD path` be answered.
  void release(String method, String path) {
    _held.remove(_key(method, path))?.complete();
  }

  /// How many requests `METHOD path` received.
  int count(String method, String path) => requests
      .where((request) => request.method == method && request.path == path)
      .length;

  @override
  Future<Response> send(Request request) async {
    requests.add(request);
    final key = _key(request.method, request.path);
    final held = _held[key];
    if (held != null) await held.future;
    final answer = _answers[key];
    if (answer == null) {
      return Response(
        status: 404,
        body: jsonEncode({'error': 'no route scripted for $key'}),
      );
    }
    final response = answer(request);
    if (!response.ok) {
      throw bridgeFailure(response.status, response.body);
    }
    return response;
  }

  @override
  Stream<String> lines(Request request) =>
      throw StateError('a scripted transport opens no stream');
}
