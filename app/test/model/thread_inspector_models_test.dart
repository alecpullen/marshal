import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/thread_inspector_models.dart';

/// A transport no route reaches: these models are only built here, never read.
class _Unused implements Transport {
  @override
  Future<Response> send(Request request) async =>
      const Response(status: 404, body: '{"error":"no such route"}');

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}

/// The five models an agent thread's inspector tabs read, owned by one object
/// (F9 decision 4): built from the thread's own ids, released together, and
/// released only once.
void main() {
  test('the holder builds the five models from the thread it was given', () {
    final models = ThreadInspectorModels(
      BridgeClient(_Unused()),
      agentId: 'a-1',
      sessionId: 'a-1',
      root: '/home/u/marshal',
    );

    // Each tab reads the thread's own ids: the agent its changes are, the
    // project root its files are under, and the session its nodes are in.
    expect(models.changes.agentId, 'a-1');
    expect(models.changes.sessionId, 'a-1');
    expect(models.files.root, '/home/u/marshal');
    expect(models.terminal.agentId, 'a-1');
    expect(models.preview.agentId, 'a-1');
    expect(models.inspect.sessionId, 'a-1');

    // Nothing is released before the thread closes.
    expect(() => models.inspect.addListener(() {}), returnsNormally);

    models.dispose();
    // Closed, the model no longer answers a listener.
    expect(() => models.inspect.addListener(() {}), throwsA(anything));
    // And closing the place twice is not a fault.
    expect(models.dispose, returnsNormally);
  });

  test('an ordinary session starts only its Inspect read', () async {
    final transport = _Scripted();
    final models = ThreadInspectorModels(
      BridgeClient(transport),
      agentId: 's-1',
      sessionId: 's-1',
      opener: () async {},
    );

    models.start();
    await Future<void>.delayed(Duration.zero);
    await Future<void>.delayed(Duration.zero);
    models.dispose();

    expect(transport.paths, [
      '/api/sessions/s-1/last-request',
    ], reason: 'the change set is an agent read an ordinary session has not');
  });

  test('an agent starts its change set and its Inspect read', () async {
    final transport = _Scripted();
    final models = ThreadInspectorModels(
      BridgeClient(transport),
      agentId: 'a-1',
      sessionId: 'a-1',
    );

    models.start();
    await Future<void>.delayed(Duration.zero);
    await Future<void>.delayed(Duration.zero);
    models.dispose();

    expect(transport.paths, contains('/api/agents/a-1/diff'));
    expect(transport.paths, contains('/api/sessions/a-1/last-request'));
  });

  test('a child starts no parent last-request read', () async {
    final transport = _Scripted();
    final models = ThreadInspectorModels(
      BridgeClient(transport),
      agentId: 's-1',
      sessionId: 's-1',
      subagentId: 7,
      opener: () async {},
    );

    models.start();
    await Future<void>.delayed(Duration.zero);
    await Future<void>.delayed(Duration.zero);
    models.dispose();

    expect(
      transport.paths.where((path) => path.contains('last-request')),
      isEmpty,
      reason: 'the last request is the session’s, with no scope for a child',
    );
  });
}

/// A transport that records every request and answers the routes the
/// inspector reads with empty, valid bodies.
class _Scripted implements Transport {
  final paths = <String>[];

  @override
  Future<Response> send(Request request) async {
    paths.add(request.path);
    final path = request.path;
    if (path.endsWith('/gate')) return const Response(status: 204);
    if (path.endsWith('/diff')) {
      return const Response(status: 200, body: '{"files":[],"diff":""}');
    }
    if (path.endsWith('/step-diffs')) {
      return const Response(status: 200, body: '{"steps":[]}');
    }
    if (path.endsWith('/review/comments')) {
      return const Response(status: 200, body: '{"comments":[]}');
    }
    if (path.endsWith('/last-request')) {
      return const Response(status: 200, body: '{"request":null}');
    }
    return const Response(status: 404, body: '{"error":"no such route"}');
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}
