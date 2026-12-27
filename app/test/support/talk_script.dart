import 'dart:async';
import 'dart:convert';

import 'package:flutter/widgets.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/threads_model.dart';

import 'talk_screens.dart';

/// A host scripted by a test: it holds one thread, records what is sent and
/// answers a press when the test says.
class TalkScript extends TalkTransport {
  TalkScript({Thread? thread})
    : thread =
          thread ?? talkReadyThread(talkCard(ThreadReadyState.threadReadyOpen));

  /// The thread as the host holds it now.
  Thread thread;

  /// What Factory watch waits for on this host, or null.
  WatchAsk? watch;

  /// Every request that changes something, in order.
  final sent = <Request>[];

  /// The presses among them, with their bodies.
  List<Map<String, dynamic>> get presses => [
    for (final request in sent)
      if (request.path.endsWith('/press'))
        jsonDecode(jsonEncode(request.body)) as Map<String, dynamic>,
  ];

  /// Holds a press's answer until it completes.
  Completer<void>? gate;

  /// Holds the answer to making a thread until it completes.
  Completer<void>? creating;

  /// Refuses to make a thread, in these words.
  String? createRefusal;

  /// What a press and *Keep talking* answer: the status, and for a refusal its
  /// code. Null as a status loses the answer.
  int? status = 200;
  String error = '';

  /// Makes the next read of the thread fail.
  bool unreadable = false;

  /// What the thread is after a press.
  Thread? after;

  /// Refuses the next send once for a project's permission, naming these
  /// folders, then answers normally.
  List<String>? refusePermission;
  String refusedAgent = 'Claude Agent';

  int reads = 0;

  final changes = ChangeNotifier();
  int version = 0;

  late final threads = ThreadsModel(
    changes: changes,
    hosts: () => const ['local'],
    version: (_) => version,
    clientFor: client,
  );

  BridgeClient client(String host) => BridgeClient(this);

  /// The host says its threads changed, and holds [next].
  void change([Thread? next]) {
    thread = next ?? thread;
    version++;
    // ignore: invalid_use_of_protected_member, invalid_use_of_visible_for_testing_member
    changes.notifyListeners();
  }

  static Response _json(Object value) =>
      Response(status: 200, body: jsonEncode(value));

  @override
  Future<Response> send(Request request) async {
    final path = request.path;
    if (request.method == 'GET' && path == '/api/threads') {
      return _json(ThreadList(threads: [thread], watch: watch).toJson());
    }
    if (request.method == 'GET' && path == '/api/threads/${thread.id}') {
      reads++;
      if (unreadable) throw BridgeFailure(503, 'unavailable');
      return _json(thread.toJson());
    }
    if (request.method == 'PUT' && path == '/api/external-agents/projects') {
      sent.add(request);
      return const Response(status: 200, body: '{}');
    }
    if (request.method == 'POST' &&
        (path == '/api/threads' || path.startsWith('/api/threads/'))) {
      sent.add(request);
      if (_permissionRefusal() case final refusal?) return refusal;
      if (path == '/api/threads') {
        await creating?.future;
        if (createRefusal case final words?) {
          return Response(status: 400, body: jsonEncode({'error': words}));
        }
        thread = after ?? thread;
        return Response(status: 201, body: jsonEncode(thread.toJson()));
      }
      if (path.endsWith('/messages')) {
        thread = after ?? thread;
        return _json(thread.toJson());
      }
      await gate?.future;
      thread = after ?? thread;
      final answer = status;
      if (answer == null) throw StateError('the connection dropped');
      return answer == 200
          ? _json(thread.toJson())
          : Response(status: answer, body: jsonEncode({'error': error}));
    }
    if (path.endsWith('/documents') && (thread.documents ?? 0) == 0) {
      return _json(const ThreadDocuments(documents: []).toJson());
    }
    return super.send(request);
  }

  Response? _permissionRefusal() {
    final projects = refusePermission;
    if (projects == null) return null;
    refusePermission = null;
    return Response(
      status: 403,
      body: jsonEncode({
        'error': '$refusedAgent may not run in ${projects.first} yet.',
        'code': 'agent_not_allowed',
        'agent': refusedAgent,
        'projects': projects,
      }),
    );
  }
}
