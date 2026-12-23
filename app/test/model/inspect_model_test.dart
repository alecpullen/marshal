import 'dart:async';
import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/inspect_model.dart';
import 'package:marshal_app/src/model/preview_model.dart';

import '../support/fake_bridge.dart';
import '../support/sockets.dart';

FakeReply _json(Object body, [int status = 200]) => FakeReply(
  status,
  headers: const {'content-type': 'application/json'},
  body: jsonEncode(body),
);

void main() {
  late FakeBridge bridge;
  late BridgeClient client;

  setUp(() async {
    HttpOverrides.global = null;
    final box = await socketBridge();
    bridge = box.bridge;
    client = BridgeClient(box.transport);
  });

  tearDown(() => bridge.close());

  test('lists declared ports, and opens one through the bridge', () async {
    bridge
      ..reply(
        'POST',
        '/api/agents/a-1/preview/5173',
        _json({'url': '/preview/a-1/5173/?t=tok'}),
      )
      ..reply(
        'POST',
        '/api/agents/a-1/preview/8080',
        _json({'error': 'port is not declared for preview'}, 403),
      );
    final model = PreviewModel(client, agentId: 'a-1', ports: const [5173]);

    expect(model.ports, [5173]);
    expect(model.urlFor(5173), isNull);

    final url = await model.open(5173);
    expect(url, '/preview/a-1/5173/?t=tok');
    expect(model.urlFor(5173), '/preview/a-1/5173/?t=tok');

    // A second open is free: the URL is kept.
    await model.open(5173);
    expect(
      bridge.requests.where((r) => r.uri == '/api/agents/a-1/preview/5173'),
      hasLength(1),
    );

    // A port the workspace does not declare is refused, and says why.
    model.setPorts(const [5173, 8080]);
    expect(await model.open(8080), isNull);
    expect(model.errorFor(8080), isNotNull);
  });

  test('inspect shows the node’s facts', () async {
    bridge.reply(
      'GET',
      '/api/sessions/s-1/nodes/n1',
      _json(
        NodeDetailResponse(
          node: const WireNode(
            id: 'n1',
            kind: 'tool',
            tool: WireTool(
              name: 'file.edit',
              display: 'Edit file',
              calls: [
                WireCall(
                  callID: 'call_8f21c0',
                  approval: 'auto',
                  risk: 'low',
                  durationMs: 300,
                ),
              ],
            ),
          ),
          detail: const NodeDetail(
            step: StepDetail(owner: 'agent', why: 'Drop the dead entries'),
            calls: [
              CallDetail(
                callID: 'call_8f21c0',
                toolName: 'file.edit',
                output: 'Applied 1 edit.',
                args: '{"path":"index.json"}',
              ),
            ],
            thinking: [
              ThoughtDetail(text: 'The fold test loads the other one.'),
            ],
          ),
        ).toJson(),
      ),
    );
    final model = InspectModel(client, sessionId: 's-1');

    await model.select('n1');

    expect(model.nodeId, 'n1');
    expect(model.loading, isFalse);
    final facts = model.facts;
    expect(facts.title, 'Edit file');
    expect(facts.actor, 'agent');
    expect(facts.why, 'Drop the dead entries');
    expect(facts.took, '300 ms');
    expect(facts.approval, 'auto · low');
    expect(facts.callId, 'call_8f21c0');
    expect(facts.output, 'Applied 1 edit.');
    expect(facts.arguments, '{"path":"index.json"}');
    expect(facts.thinking.single, 'The fold test loads the other one.');
  });

  test(
    'clearing the tab while a node is being read stops the spinner',
    () async {
      // A slower earlier read belongs to the node the person left. Its guarded
      // finally skips this selection's seq, so clearing the tab must stop the
      // spinner itself rather than waiting for that read to land.
      bridge.reply(
        'GET',
        '/api/sessions/s-1/nodes/n1',
        FakeReply(
          200,
          headers: const {'content-type': 'application/json'},
          body: jsonEncode(
            NodeDetailResponse(
              node: const WireNode(
                id: 'n1',
                kind: 'step',
                step: WireStep(headline: 'Run the bridge suite'),
              ),
              detail: const NodeDetail(),
            ).toJson(),
          ),
          delay: const Duration(milliseconds: 50),
        ),
      );
      final model = InspectModel(client, sessionId: 's-1');
      addTearDown(model.dispose);

      final reading = model.select('n1');
      expect(model.loading, isTrue);

      await model.select(null);
      expect(model.nodeId, isNull);
      expect(model.loading, isFalse);
      expect(model.facts.title, isEmpty);

      await reading;
      expect(
        model.loading,
        isFalse,
        reason: 'the stale read cannot restart a spinner on the cleared tab',
      );
    },
  );

  group('a session the bridge no longer tracks', () {
    // The Studio showed "bridge: unknown session" in Inspect beside a live
    // transcript: the node route answers only for a session the bridge tracks,
    // and the transcript had been read while it still did.
    const node = NodeDetailResponse(
      node: WireNode(
        id: 'n1',
        kind: 'step',
        step: WireStep(headline: 'Run the bridge suite'),
      ),
      detail: NodeDetail(),
    );
    final unknown = _json({'error': 'bridge: unknown session'}, 404);

    test('is opened, and the node is read again', () async {
      bridge
        ..replyOnce('GET', '/api/sessions/s-1/nodes/n1', unknown)
        ..reply('GET', '/api/sessions/s-1/nodes/n1', _json(node.toJson()))
        ..reply('POST', '/api/sessions/s-1/load', _json({'sessionId': 's-1'}));
      final model = InspectModel(
        client,
        sessionId: 's-1',
        opener: () => client.openSession('s-1'),
      );

      await model.select('n1');

      expect(model.error, isNull);
      expect(model.facts.title, 'Run the bridge suite');
      expect(
        [for (final r in bridge.requests) '${r.method} ${r.uri}'],
        [
          'GET /api/sessions/s-1/nodes/n1',
          'POST /api/sessions/s-1/load',
          'GET /api/sessions/s-1/nodes/n1',
        ],
      );
    });

    test('an agent has no opener, so the refusal is the answer', () async {
      bridge.reply('GET', '/api/sessions/a-1/nodes/n1', unknown);
      final model = InspectModel(client, sessionId: 'a-1');

      await model.select('n1');

      expect(model.error, 'bridge: unknown session');
      expect(bridge.requests, hasLength(1));
    });

    test('a session that cannot be opened says why, once', () async {
      bridge
        ..reply('GET', '/api/sessions/s-1/nodes/n1', unknown)
        ..reply('POST', '/api/sessions/s-1/load', unknown);
      final model = InspectModel(
        client,
        sessionId: 's-1',
        opener: () => client.openSession('s-1'),
      );

      await model.select('n1');

      expect(model.error, 'bridge: unknown session');
      expect(bridge.requests, hasLength(2), reason: 'no second read');
    });
  });

  test('inspect appends a call’s workspace lifecycle facts', () async {
    NodeDetailResponse answer(SubagentWorkspace? workspace) =>
        NodeDetailResponse(
          node: const WireNode(
            id: 'n1',
            kind: 'tool',
            tool: WireTool(
              name: 'agent.integrate',
              display: 'Integrate task-1',
            ),
          ),
          detail: NodeDetail(
            calls: [
              CallDetail(
                callID: 'call_1',
                toolName: 'agent.integrate',
                output: 'task_key: task-1',
                workspace: workspace,
              ),
            ],
          ),
        );

    Future<InspectFacts> factsFor(SubagentWorkspace? workspace) async {
      bridge.reply(
        'GET',
        '/api/sessions/s-1/nodes/n1',
        _json(answer(workspace).toJson()),
      );
      final model = InspectModel(client, sessionId: 's-1');
      await model.select('n1');
      return model.facts;
    }

    // A recorded integration reports its candidate and its own states.
    final known = await factsFor(
      const SubagentWorkspace(
        taskKey: 'task-1',
        mode: 'isolated',
        root: '/worktrees/task-1',
        candidateSHA: '2222222',
        targetBranch: 'main',
        execution: 'done',
        integration: 'integrated',
        cleanup: 'integrated_cleanup_pending',
        reason: 'merged; the worktree is still present',
      ),
    );
    for (final want in [
      'workspace: isolated · /worktrees/task-1',
      'task: task-1',
      'candidate: 2222222',
      'target: main',
      'execution: done',
      'integration: integrated',
      'cleanup: integrated, cleanup pending',
      'reason: merged; the worktree is still present',
    ]) {
      expect(known.output, contains(want));
    }
    // The receipt's own output is still there, above the evidence.
    expect(known.output, startsWith('task_key: task-1'));

    // A conflict is not a success, and an absent candidate says so.
    final conflicted = await factsFor(
      const SubagentWorkspace(
        taskKey: 'task-1',
        integration: 'conflict',
        cleanup: 'retained',
      ),
    );
    expect(conflicted.output, contains('integration: conflict'));
    expect(conflicted.output, contains('cleanup: retained'));
    expect(conflicted.output, contains('candidate: none recorded'));

    // A candidate nobody integrated is never shown as integrated, and an
    // interrupted record's unknown state is not invented.
    final unintegrated = await factsFor(
      const SubagentWorkspace(taskKey: 'task-1', candidateSHA: 'abc1234'),
    );
    expect(unintegrated.output, contains('candidate: abc1234'));
    expect(unintegrated.output, contains('integration: not recorded'));
    expect(unintegrated.output, isNot(contains('integration: integrated')));

    // A pending integration is stated as pending, not as done.
    final pending = await factsFor(
      const SubagentWorkspace(taskKey: 'task-1', integration: 'intent'),
    );
    expect(pending.output, contains('integration: pending'));

    // A legacy call with no payload keeps exactly the output it had.
    final legacy = await factsFor(null);
    expect(legacy.output, 'task_key: task-1');
  });

  test('the model request loads on demand', () async {
    bridge.reply(
      'GET',
      '/api/sessions/s-1/last-request',
      _json(
        LastRequest(
          request: ModelRequest(
            attemptID: 7,
            model: 'claude-sonnet-4',
            messages: const [
              RequestMessage(role: 'user', content: 'Clean up the fixtures.'),
            ],
            tools: const [],
            options: const RequestOptions(streaming: true),
            outcome: const RequestOutcome(status: 'ok'),
          ),
        ).toJson(),
      ),
    );
    final model = InspectModel(client, sessionId: 's-1');

    // Nothing is read until the tab is opened.
    expect(model.modelRequest, isNull);
    expect(bridge.requests, isEmpty);

    await model.loadRequest();

    expect(model.modelRequest, contains('claude-sonnet-4'));
    expect(model.modelRequest, contains('Clean up the fixtures.'));
    expect(
      bridge.requests.where((r) => r.uri == '/api/sessions/s-1/last-request'),
      hasLength(1),
    );
  });

  test(
    'a request in flight notifies nobody once the thread has closed',
    () async {
      final held = _HeldTransport();
      final model = InspectModel(BridgeClient(held), sessionId: 's-1');

      final reading = model.loadRequest();
      // The thread place closes while the bridge has not answered: the request
      // still lands, and its answer must not reach a disposed model.
      model.dispose();
      held.release();

      await reading;
    },
  );

  test('a cold open racing stack load sends one open', () async {
    final node = NodeDetailResponse(
      node: WireNode(
        id: 'n1',
        kind: 'step',
        step: WireStep(headline: 'Run the bridge suite'),
      ),
      detail: NodeDetail(),
    );
    bridge
      ..replyOnce(
        'GET',
        '/api/sessions/s-1/nodes/n1',
        _json({'error': 'bridge: unknown session'}, 404),
      )
      ..reply('GET', '/api/sessions/s-1/nodes/n1', _json(node.toJson()))
      ..replyOnce(
        'GET',
        '/api/sessions/s-1/last-request',
        _json({'error': 'bridge: unknown session'}, 404),
      )
      ..reply(
        'GET',
        '/api/sessions/s-1/last-request',
        _json(LastRequest(request: null).toJson()),
      );
    var opens = 0;
    final model = InspectModel(
      client,
      sessionId: 's-1',
      opener: () async {
        opens++;
        await Future<void>.delayed(const Duration(milliseconds: 20));
      },
    );

    await Future.wait([model.select('n1'), model.loadRequest()]);

    expect(opens, 1, reason: 'one in-flight open shared by both reads');
    expect(model.error, isNull);
    expect(model.facts.title, 'Run the bridge suite');
    expect(model.modelRequest, 'This agent has made no request.');
    expect(
      bridge.requests.where((r) => r.uri == '/api/sessions/s-1/nodes/n1'),
      hasLength(2),
      reason: 'the selected detail is refreshed once after the open',
    );
    expect(
      bridge.requests.where((r) => r.uri == '/api/sessions/s-1/last-request'),
      hasLength(2),
      reason: 'the request history is read once more after the open',
    );
  });

  test('a second refusal after the open is the read’s answer', () async {
    bridge
      ..replyOnce(
        'GET',
        '/api/sessions/s-1/nodes/n1',
        _json({'error': 'bridge: unknown session'}, 404),
      )
      ..replyOnce(
        'GET',
        '/api/sessions/s-1/nodes/n1',
        _json({'error': 'bridge: unknown session'}, 404),
      );
    var opens = 0;
    final model = InspectModel(
      client,
      sessionId: 's-1',
      opener: () async {
        opens++;
      },
    );

    await model.select('n1');

    expect(opens, 1, reason: 'the missing binding is retried once, never more');
    expect(model.error, 'bridge: unknown session');
    expect(model.facts.title, isEmpty);
    expect(
      bridge.requests.where((r) => r.method == 'GET'),
      hasLength(2),
      reason: 'one read, one retry after the open',
    );
  });

  test('an empty request history says the session made no request', () async {
    bridge.reply(
      'GET',
      '/api/sessions/s-1/last-request',
      _json(LastRequest(request: null).toJson()),
    );
    final model = InspectModel(client, sessionId: 's-1');

    await model.loadRequest();

    expect(model.modelRequest, 'This agent has made no request.');
  });

  test('a denial is never retried, and opens nothing', () async {
    bridge.reply(
      'GET',
      '/api/sessions/s-1/nodes/n1',
      _json({'error': 'permission denied'}, 403),
    );
    var opens = 0;
    final model = InspectModel(
      client,
      sessionId: 's-1',
      opener: () async {
        opens++;
      },
    );

    await model.select('n1');

    expect(opens, 0, reason: 'a denial is not a missing binding');
    expect(model.error, 'permission denied');
    expect(model.stale, isFalse);
    expect(bridge.requests, hasLength(1));
  });

  test('an unreachable daemon is not retried, and opens nothing', () async {
    final offline = _OfflineTransport();
    var opens = 0;
    final model = InspectModel(
      BridgeClient(offline),
      sessionId: 's-1',
      opener: () async {
        opens++;
      },
    );

    await model.select('n1');

    expect(
      opens,
      0,
      reason: 'offline is not the bridge naming a missing session',
    );
    expect(model.error, 'The Studio could not reach the daemon.');
    expect(model.stale, isFalse);
    expect(offline.calls, 1, reason: 'one read, no retry');
  });

  test('A→B selection ignores a late A', () async {
    NodeDetailResponse node(String id, String title) => NodeDetailResponse(
      node: WireNode(
        id: id,
        kind: 'step',
        step: WireStep(headline: title),
      ),
      detail: const NodeDetail(),
    );
    bridge
      ..reply(
        'GET',
        '/api/sessions/s-1/nodes/a',
        FakeReply(
          200,
          headers: const {'content-type': 'application/json'},
          body: jsonEncode(node('a', 'Run the first step').toJson()),
          delay: const Duration(milliseconds: 50),
        ),
      )
      ..reply(
        'GET',
        '/api/sessions/s-1/nodes/b',
        _json(node('b', 'Run the second step').toJson()),
      );
    final model = InspectModel(client, sessionId: 's-1');

    final lateA = model.select('a');
    await model.select('b');
    await lateA;

    expect(model.nodeId, 'b');
    expect(model.error, isNull);
    expect(model.facts.title, 'Run the second step');
  });

  test('prior data is kept only for the same selection, as stale', () async {
    NodeDetailResponse node(String title) => NodeDetailResponse(
      node: WireNode(
        id: 'n1',
        kind: 'step',
        step: WireStep(headline: title),
      ),
      detail: const NodeDetail(),
    );
    final path = '/api/sessions/s-1/nodes/n1';
    bridge.reply('GET', path, _json(node('Run the bridge suite').toJson()));
    final model = InspectModel(client, sessionId: 's-1');

    await model.select('n1');
    expect(model.stale, isFalse);
    expect(model.facts.title, 'Run the bridge suite');

    // A retry of the same selection fails: the last good detail stays,
    // marked stale, with the failed read's technical detail.
    bridge.reply('GET', path, _json({'error': 'the bridge faulted'}, 502));
    await model.select('n1');

    expect(model.stale, isTrue);
    expect(model.facts.title, 'Run the bridge suite');
    expect(model.error, 'the bridge faulted');
    expect(model.technical, contains('HTTP 502'));

    // The stale detail carries the age of the read that last answered: a
    // failed retry says how old the last good detail is.

    // Another selection fails: the old selection's data is not kept.
    bridge.reply(
      'GET',
      '/api/sessions/s-1/nodes/n2',
      _json({'error': 'the bridge faulted'}, 502),
    );
    await model.select('n2');

    expect(model.stale, isFalse);
    expect(model.facts.title, isEmpty);
    expect(model.error, 'the bridge faulted');
    expect(model.technical, contains('HTTP 502'));

    // A successful read of the selection clears stale and the technical detail.
    bridge.reply('GET', path, _json(node('Run the bridge suite').toJson()));
    await model.select('n1');

    expect(model.stale, isFalse);
    expect(model.error, isNull);
    expect(model.technical, isNull);
    expect(model.facts.title, 'Run the bridge suite');
  });

  test('a stale detail keeps the age of its last good read', () async {
    final node = NodeDetailResponse(
      node: WireNode(
        id: 'n1',
        kind: 'step',
        step: WireStep(headline: 'Run the bridge suite'),
      ),
      detail: const NodeDetail(),
    );
    final path = '/api/sessions/s-1/nodes/n1';
    bridge.reply('GET', path, _json(node.toJson()));
    var now = DateTime.utc(2026, 11, 17, 12);
    final model = InspectModel(client, sessionId: 's-1', now: () => now);

    await model.select('n1');
    expect(model.staleAge, isNull);

    // The retry fails four minutes after the last read answered: the stale
    // detail reports the age of that read, not "now".
    bridge.reply('GET', path, _json({'error': 'the bridge faulted'}, 502));
    now = now.add(const Duration(minutes: 4));
    await model.select('n1');

    expect(model.stale, isTrue);
    expect(model.staleAge, '4m');

    // Another selection clears the age with the facts it belonged to.
    bridge.reply(
      'GET',
      '/api/sessions/s-1/nodes/n2',
      _json({'error': 'the bridge faulted'}, 502),
    );
    await model.select('n2');

    expect(model.staleAge, isNull);
  });

  test('a node read names the correct child identity', () async {
    final node = NodeDetailResponse(
      node: WireNode(
        id: 'n1',
        kind: 'step',
        step: WireStep(headline: 'Run the bridge suite'),
      ),
      detail: const NodeDetail(),
    );
    bridge.reply('GET', '/api/sessions/s-1/nodes/n1', _json(node.toJson()));
    final model = InspectModel(client, sessionId: 's-1', subagentId: 7);

    await model.select('n1');

    expect(model.facts.title, 'Run the bridge suite');
    expect(
      bridge.requests.single.uri,
      contains('subagent=7'),
      reason: 'the node of a child transcript is read as that child',
    );
  });

  test('a child does not show the parent’s last request', () async {
    final model = InspectModel(client, sessionId: 's-1', subagentId: 7);

    await model.loadRequest();

    expect(
      bridge.requests.where((r) => r.uri.contains('last-request')),
      isEmpty,
      reason: 'the last request is the session’s, with no scope for a child',
    );
    expect(
      model.modelRequest,
      'The parent agent’s request is not shown for a subagent.',
    );
  });
}

/// A transport that never reaches the daemon: the request fails before any
/// answer arrives, which is what a dropped connection looks like.
class _OfflineTransport implements Transport {
  int calls = 0;

  @override
  Future<Response> send(Request request) async {
    calls++;
    throw const BridgeUnreachable();
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}

/// A transport whose answer waits for the test: a read can be in flight while
/// the model it feeds is disposed, which is what a thread closing mid-read
/// does.
class _HeldTransport implements Transport {
  Completer<Response>? _read;
  bool _released = false;

  @override
  Future<Response> send(Request request) {
    if (_released) {
      return Future.value(
        const Response(status: 404, body: '{"error":"no canned route"}'),
      );
    }
    final read = Completer<Response>();
    _read = read;
    return read.future;
  }

  /// Answers the read that is in flight, as the bridge does after the thread
  /// that asked it has closed.
  void release() {
    _released = true;
    _read?.complete(
      const Response(status: 404, body: '{"error":"no canned route"}'),
    );
    _read = null;
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}
