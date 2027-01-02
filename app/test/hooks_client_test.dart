import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';

import 'support/fake_bridge.dart';
import 'support/sockets.dart';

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

  test('hooks round trip escapes the agent and decodes the reply', () async {
    bridge.reply(
      'POST',
      '/api/agents/agent%2Fone/hooks',
      _json({
        'revision': 'r2',
        'visibility': 'normal',
        'enabled': true,
        'maxContinuations': 2,
        'items': [
          {
            'source': 'project',
            'id': 'fmt',
            'state': 'enabled',
            'configured': true,
            'effective': true,
            'default': false,
            'canRun': true,
            'canWrite': true,
            'definition': {
              'id': 'fmt',
              'event': 'post_tool_use',
              'command': '.marshal/hooks/fmt.sh',
            },
          },
        ],
        'totals': {
          'count': 3,
          'failures': 1,
          'timeouts': 1,
          'subsequentlyVerified': 2,
        },
        'blockedCompletion': {
          'turnId': 'turn-4',
          'cause': 'hook blocked completion',
          'draft': 'DRAFT',
          'changesKnown': true,
          'canRetry': true,
        },
      }),
    );

    const request = HooksRequest(
      action: 'review',
      source: 'project',
      id: 'fmt',
      revision: 'r1',
      hookSelections: [
        HookSelection(
          source: 'project',
          id: 'fmt',
          fingerprint: 'fp-1',
          decision: 'approve',
        ),
      ],
    );
    final reply = await client.hooks('agent/one', request);

    final recorded = bridge.requests.single;
    expect(recorded.method, 'POST');
    expect(recorded.uri, '/api/agents/agent%2Fone/hooks');
    final body = jsonDecode(recorded.body) as Map<String, dynamic>;
    expect(body['action'], 'review');
    expect(body['source'], 'project');
    expect(body['id'], 'fmt');
    expect(body['revision'], 'r1');
    expect(body['hookSelections'], [
      {
        'source': 'project',
        'id': 'fmt',
        'fingerprint': 'fp-1',
        'decision': 'approve',
      },
    ]);

    expect(reply.revision, 'r2');
    expect(reply.maxContinuations, 2);
    expect(reply.items, hasLength(1));
    expect(reply.items!.single.id, 'fmt');
    expect(reply.totals!.timeouts, 1);
    expect(reply.blockedCompletion!.draft, 'DRAFT');
  });

  test('restricted hooks propagates the refusal once', () async {
    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json({'error': 'settling trust is disabled on this listener'}, 403),
    );

    await expectLater(
      client.hooks('a-1', const HooksRequest(action: 'save')),
      throwsA(
        isA<BridgeFailure>()
            .having((f) => f.status, 'status', 403)
            .having(
              (f) => f.message,
              'message',
              contains('disabled on this listener'),
            ),
      ),
    );
    expect(bridge.requests, hasLength(1));
  });

  test('owner review reads the encoded project query', () async {
    bridge.reply(
      'GET',
      '/api/projects/trust',
      _json({
        'project': '/home/u/alpha',
        'daemon': 'unix:/tmp/d.sock',
        'state': 'untrusted',
        'hasConfig': true,
        'fingerprint': 'fp-1',
        'files': [
          {'path': 'AGENTS.md', 'digest': 'abc'},
        ],
        'hooks': [
          {
            'source': 'project',
            'id': 'fmt',
            'state': 'needs_approval',
            'configured': true,
            'effective': false,
            'default': false,
            'canRun': false,
            'canWrite': true,
            'fingerprint': 'hfp-1',
            'definition': {
              'id': 'fmt',
              'event': 'post_tool_use',
              'command': 'fmt',
            },
          },
        ],
      }),
    );

    final review = await client.projectTrust('/home/u/alpha');

    final recorded = bridge.requests.single;
    expect(recorded.method, 'GET');
    expect(recorded.uri, '/api/projects/trust?project=%2Fhome%2Fu%2Falpha');
    expect(review['project'], '/home/u/alpha');
    final hooks = review['hooks'] as List<dynamic>;
    expect(hooks, hasLength(1));
  });

  test(
    'owner stale returns the replacement review without resubmitting',
    () async {
      bridge.reply(
        'POST',
        '/api/projects/trust',
        _json({
          'project': '/home/u/alpha',
          'daemon': 'unix:/tmp/d.sock',
          'state': 'untrusted',
          'hasConfig': true,
          'fingerprint': 'fp-2',
          'files': [
            {'path': 'AGENTS.md', 'digest': 'changed'},
          ],
          'stale': true,
        }, 409),
      );
      // A stale 409 body carries the `stale` flag the transport parses.

      final answer = const HookTrustDecision(
        project: '/home/u/alpha',
        daemon: 'unix:/tmp/d.sock',
        fingerprint: 'fp-1',
        decision: 'trust_permanent',
        hookSelections: [
          HookSelection(
            source: 'project',
            id: 'fmt',
            fingerprint: 'hfp-1',
            decision: 'approve',
          ),
        ],
      );
      final review = await client.decideProjectTrust(answer);

      expect(review['stale'], isTrue);
      expect(review['fingerprint'], 'fp-2');
      expect(bridge.requests, hasLength(1));
      final body =
          jsonDecode(bridge.requests.single.body) as Map<String, dynamic>;
      expect(body['project'], '/home/u/alpha');
      expect(body['daemon'], 'unix:/tmp/d.sock');
      expect(body['decision'], 'trust_permanent');
      expect(body['fingerprint'], 'fp-1');
      expect(body['hookSelections'], hasLength(1));
    },
  );

  test('owner decision returns the settled review on 200', () async {
    bridge.reply(
      'POST',
      '/api/projects/trust',
      _json({
        'project': '/home/u/alpha',
        'daemon': 'unix:/tmp/d.sock',
        'state': 'trusted',
        'hasConfig': true,
        'fingerprint': 'fp-1',
        'files': <Object?>[],
        'hooks': <Object?>[],
        'stale': false,
      }),
    );

    final review = await client.decideProjectTrust(
      const HookTrustDecision(
        project: '/home/u/alpha',
        daemon: 'unix:/tmp/d.sock',
        fingerprint: 'fp-1',
        decision: 'dont_trust',
      ),
    );

    expect(review['state'], 'trusted');
    expect(review['stale'], isFalse);
    expect(bridge.requests, hasLength(1));
    final body =
        jsonDecode(bridge.requests.single.body) as Map<String, dynamic>;
    expect(body['project'], '/home/u/alpha');
    expect(body['daemon'], 'unix:/tmp/d.sock');
    expect(body['decision'], 'dont_trust');
    expect(body.containsKey('hookSelections'), isFalse);
  });

  test('owner foreign-daemon conflict is a failure, not a review', () async {
    bridge.reply(
      'POST',
      '/api/projects/trust',
      _json({'error': 'this review belongs to another daemon'}, 409),
    );

    await expectLater(
      client.decideProjectTrust(
        const HookTrustDecision(
          project: '/home/u/alpha',
          daemon: 'unix:/tmp/other.sock',
          fingerprint: 'fp-1',
          decision: 'dont_trust',
        ),
      ),
      throwsA(
        isA<BridgeFailure>()
            .having((f) => f.status, 'status', 409)
            .having((f) => f.message, 'message', contains('another daemon')),
      ),
    );
    expect(bridge.requests, hasLength(1));
  });
}
