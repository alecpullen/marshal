import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart' show BridgeFailure;
import 'package:marshal_app/src/model/hooks_model.dart';
import 'package:marshal_app/src/model/project_model.dart';

import 'support/fake_bridge.dart';
import 'support/sockets.dart';

FakeReply _json(Object body, [int status = 200, Duration? delay]) => FakeReply(
  status,
  headers: const {'content-type': 'application/json'},
  body: jsonEncode(body),
  delay: delay,
);

Map<String, dynamic> _hook({
  String source = 'project',
  String id = 'fmt',
  String state = 'needs_approval',
  String? fingerprint = 'fp-1',
  String command = '.marshal/hooks/fmt.sh',
}) => {
  'source': source,
  'id': id,
  'state': state,
  'approval': state == 'needs_approval' ? 'needs review' : 'approved',
  'fingerprint': fingerprint,
  'configured': true,
  'effective': false,
  'default': false,
  'canRun': false,
  'canWrite': true,
  'preferenceSource': 'project',
  'definition': {
    'id': id,
    'name': 'Format Go files',
    'event': 'post_tool_use',
    'command': command,
    'dataAccess': 'summary',
    'onError': 'warn',
  },
};

Map<String, dynamic> _listReply({
  String revision = 'r1',
  List<Map<String, dynamic>>? items,
  Map<String, dynamic>? blocked,
}) => {
  'revision': revision,
  'visibility': 'normal',
  'enabled': true,
  'maxContinuations': 1,
  'items': ?items,
  'blockedCompletion': ?blocked,
};

void main() {
  setUp(() => HttpOverrides.global = null);

  var counter = 0;
  Future<(FakeBridge, BridgeClient)> newBridge() async {
    final box = await socketBridge('hooks-${counter++}.sock');
    return (box.bridge, BridgeClient(box.transport));
  }

  test(
    'independent hosts with the same hook ID never share approvals',
    () async {
      final (bridgeA, clientA) = await newBridge();
      final (bridgeB, clientB) = await newBridge();
      final a = HooksModel(clientA, 'a-1');
      final b = HooksModel(clientB, 'a-1');
      addTearDown(a.dispose);
      addTearDown(b.dispose);

      bridgeA.reply(
        'POST',
        '/api/agents/a-1/hooks',
        _json(_listReply(items: [_hook()])),
      );
      bridgeB.reply(
        'POST',
        '/api/agents/a-1/hooks',
        _json(_listReply(items: [_hook()])),
      );

      await a.list();
      await b.list();
      bridgeA.reply(
        'POST',
        '/api/agents/a-1/hooks',
        _json(
          _listReply(
            revision: 'r2',
            items: [_hook(state: 'enabled')],
          ),
        ),
      );
      await a.review(const [
        HookSelection(
          source: 'project',
          id: 'fmt',
          fingerprint: 'fp-1',
          decision: 'approve',
        ),
      ]);

      expect(a.hooks.single.state, 'enabled');
      expect(b.hooks.single.state, 'needs_approval');
      expect(bridgeA.requests, hasLength(2));
      expect(bridgeB.requests, hasLength(1));
      expect(bridgeB.requests.single.body, contains('"action":"list"'));
    },
  );

  test('a reply after disposal changes nothing and notifies nobody', () async {
    final (bridge, client) = await newBridge();
    final model = HooksModel(client, 'a-1');
    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json(
        _listReply(items: [_hook()]),
        200,
        const Duration(milliseconds: 60),
      ),
    );
    var notified = 0;
    model.addListener(() => notified++);

    final pending = model.list();
    expect(model.busy, isTrue);
    final atDispose = notified;
    model.dispose();
    await pending;

    expect(notified, atDispose);
    expect(model.listing, isNull);
  });

  test(
    'a successful inspect or preview does not lift the stale gate',
    () async {
      final (bridge, client) = await newBridge();
      final model = HooksModel(client, 'a-1');
      addTearDown(model.dispose);

      bridge.reply(
        'POST',
        '/api/agents/a-1/hooks',
        _json(_listReply(revision: 'r1', items: [_hook()])),
      );
      await model.list();
      bridge.reply(
        'POST',
        '/api/agents/a-1/hooks',
        _json({
          'enabled': true,
          'maxContinuations': 1,
          'revision': 'r2',
          'errorCode': 'changed',
          'reason': 'hook configuration changed since it was read',
        }),
      );
      await model.list();
      expect(model.stale, isTrue);

      // A read succeeds, but the listing it was made against is still stale.
      bridge.reply(
        'POST',
        '/api/agents/a-1/hooks',
        _json({
          'revision': 'r2',
          'enabled': true,
          'maxContinuations': 1,
          'items': [_hook(state: 'enabled')],
        }),
      );
      await model.inspect('project', 'fmt');
      expect(model.error, isNull);
      expect(model.stale, isTrue);

      final before = bridge.requests.length;
      await model.toggle(source: 'project', id: 'fmt', enabled: true);
      expect(bridge.requests, hasLength(before));
      expect(model.stale, isTrue);

      bridge.reply(
        'POST',
        '/api/agents/a-1/hooks',
        _json(
          _listReply(
            revision: 'r2',
            items: [_hook(state: 'enabled')],
          ),
        ),
      );
      await model.list();
      expect(model.stale, isFalse);
    },
  );

  test(
    'a successful retry that clears the block removes the blocked card',
    () async {
      final (bridge, client) = await newBridge();
      final model = HooksModel(client, 'a-1');
      addTearDown(model.dispose);

      bridge.reply(
        'POST',
        '/api/agents/a-1/hooks',
        _json(_listReply(items: [_hook(state: 'enabled')])),
      );
      await model.list();
      bridge.reply(
        'POST',
        '/api/agents/a-1/hooks',
        _json({
          'enabled': true,
          'maxContinuations': 1,
          'revision': 'r1',
          'activity': <Object?>[],
          'totals': {
            'count': 0,
            'failures': 0,
            'timeouts': 0,
            'subsequentlyVerified': 0,
          },
          'blockedCompletion': {
            'turnId': 'turn-4',
            'cause': 'hook blocked completion',
            'changesKnown': true,
            'canRetry': true,
          },
        }),
      );
      await model.loadActivity(turnID: 'turn-4');
      expect(model.blockedCompletion, isNotNull);

      bridge.reply(
        'POST',
        '/api/agents/a-1/hooks',
        _json({
          'enabled': true,
          'maxContinuations': 1,
          'revision': 'r2',
          'items': [_hook(state: 'enabled')],
        }),
      );
      await model.retry(turnID: 'turn-4');

      expect(model.error, isNull);
      expect(model.blockedCompletion, isNull);
    },
  );

  test('retry invalid clears a block that is no longer there', () async {
    final (bridge, client) = await newBridge();
    final model = HooksModel(client, 'a-1');
    addTearDown(model.dispose);

    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json({
        'enabled': true,
        'maxContinuations': 1,
        'revision': 'r1',
        'activity': <Object?>[],
        'totals': {
          'count': 0,
          'failures': 0,
          'timeouts': 0,
          'subsequentlyVerified': 0,
        },
        'blockedCompletion': {
          'turnId': 'turn-4',
          'cause': 'hook blocked completion',
          'changesKnown': true,
          'canRetry': true,
        },
      }),
    );
    await model.loadActivity(turnID: 'turn-4');
    expect(model.blockedCompletion, isNotNull);

    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json({
        'enabled': true,
        'maxContinuations': 1,
        'errorCode': 'invalid',
        'reason': 'turn is not blocked',
      }),
    );
    await model.retry(turnID: 'turn-4');

    expect(model.errorCode, 'invalid');
    expect(model.blockedCompletion, isNull);
  });

  test(
    'activity and preview replies keep their disjoint result fields',
    () async {
      final (bridge, client) = await newBridge();
      final model = HooksModel(client, 'a-1');
      addTearDown(model.dispose);

      bridge.reply(
        'POST',
        '/api/agents/a-1/hooks',
        _json({
          'enabled': true,
          'maxContinuations': 1,
          'revision': 'r1',
          'result': {
            'matched': true,
            'decision': 'allow',
            'category': 'preview',
          },
        }),
      );
      await model.preview(
        source: 'project',
        id: 'fmt',
        eventJson: '{"version":1,"event":"turn_end"}',
      );
      expect(model.result?.result?.decision, 'allow');

      bridge.reply(
        'POST',
        '/api/agents/a-1/hooks',
        _json({
          'enabled': true,
          'maxContinuations': 1,
          'revision': 'r1',
          'activity': [
            {
              'turnId': 'turn-1',
              'id': 'fmt',
              'source': 'project',
              'event': 'post_tool_use',
              'time': '2026-11-17T04:10:00Z',
              'category': 'pass',
              'reason': 'formatted',
              'intervention': false,
              'step': 2,
              'durationMs': 12,
              'used': 0,
              'limit': 1,
            },
          ],
          'totals': {
            'count': 1,
            'failures': 0,
            'timeouts': 0,
            'subsequentlyVerified': 0,
          },
        }),
      );
      await model.loadActivity();
      expect(model.activity, hasLength(1));
      expect(model.totals?.count, 1);
      // Loading activity did not erase the sample result.
      expect(model.result?.result?.decision, 'allow');
    },
  );

  test('a turn-scoped activity read keeps the full list and totals', () async {
    final (bridge, client) = await newBridge();
    final model = HooksModel(client, 'a-1');
    addTearDown(model.dispose);

    Map<String, dynamic> record(String turn, String id, int step) => {
      'turnId': turn,
      'id': id,
      'source': 'project',
      'event': 'post_tool_use',
      'time': '2026-11-17T04:10:00Z',
      'category': 'pass',
      'intervention': false,
      'step': step,
      'durationMs': 5,
      'used': 0,
      'limit': 1,
    };

    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json({
        'enabled': true,
        'maxContinuations': 1,
        'revision': 'r1',
        'activity': [record('turn-1', 'fmt', 1), record('turn-2', 'lint', 2)],
        'totals': {
          'count': 2,
          'failures': 0,
          'timeouts': 0,
          'subsequentlyVerified': 0,
        },
      }),
    );
    await model.loadActivity();
    expect(model.activity, hasLength(2));
    expect(model.totals?.count, 2);

    // The blocked-turn read names one turn: its entries join the full list
    // and its one-turn totals do not replace the retained totals.
    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json({
        'enabled': true,
        'maxContinuations': 1,
        'revision': 'r1',
        'activity': [record('turn-3', 'guard', 3)],
        'totals': {
          'count': 1,
          'failures': 1,
          'timeouts': 1,
          'subsequentlyVerified': 0,
        },
      }),
    );
    await model.loadActivity(turnID: 'turn-3');

    expect(model.activity.map((a) => a.id), ['fmt', 'lint', 'guard']);
    expect(model.totals?.count, 2);
    expect(model.totals?.failures, 0);
  });

  test(
    'scoped activity merge keeps hooks that differ only in source',
    () async {
      final (bridge, client) = await newBridge();
      final model = HooksModel(client, 'a-1');
      addTearDown(model.dispose);

      Map<String, dynamic> record(String source) => {
        'turnId': 'turn-1',
        'id': 'fmt',
        'source': source,
        'event': 'post_tool_use',
        'time': '2026-11-17T04:10:00Z',
        'category': 'pass',
        'intervention': false,
        'step': 1,
        'durationMs': 5,
        'used': 0,
        'limit': 1,
      };

      bridge.reply(
        'POST',
        '/api/agents/a-1/hooks',
        _json({
          'enabled': true,
          'maxContinuations': 1,
          'revision': 'r1',
          'activity': [record('project'), record('global')],
          'totals': {
            'count': 2,
            'failures': 0,
            'timeouts': 0,
            'subsequentlyVerified': 0,
          },
        }),
      );
      await model.loadActivity();
      expect(model.activity, hasLength(2));

      // A scoped read carries one of the two: the other source's record with
      // the same id, turn, event and step must survive.
      bridge.reply(
        'POST',
        '/api/agents/a-1/hooks',
        _json({
          'enabled': true,
          'maxContinuations': 1,
          'revision': 'r1',
          'activity': [record('project')],
          'totals': {
            'count': 1,
            'failures': 0,
            'timeouts': 0,
            'subsequentlyVerified': 0,
          },
        }),
      );
      await model.loadActivity(turnID: 'turn-1');

      expect(model.activity.map((a) => a.source), ['project', 'global']);
    },
  );

  test('a block clears when the transcript no longer holds one', () async {
    final (bridge, client) = await newBridge();
    final model = HooksModel(client, 'a-1');
    addTearDown(model.dispose);

    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json({
        'enabled': true,
        'maxContinuations': 1,
        'revision': 'r1',
        'activity': <Object?>[],
        'blockedCompletion': {
          'turnId': 'turn-4',
          'cause': 'hook blocked completion',
          'changesKnown': true,
          'canRetry': true,
        },
      }),
    );
    await model.loadActivity(turnID: 'turn-4');
    model.noteBlockedTurn('turn-4');
    expect(model.blockedCompletion, isNotNull);

    // The authoritative stack says nothing blocks any more.
    model.noteBlockedTurn(null);
    expect(model.blockedCompletion, isNull);
    expect(model.blockedTurnID, isNull);
  });

  test('a per-hook denied test does not mark the agent unavailable', () async {
    final (bridge, client) = await newBridge();
    final model = HooksModel(client, 'a-1');
    addTearDown(model.dispose);

    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json({
        'enabled': true,
        'maxContinuations': 1,
        'errorCode': 'denied',
        'reason': 'hook is not enabled or approved',
      }),
    );
    await model.test(
      source: 'project',
      id: 'fmt',
      eventJson: '{"version":1,"event":"turn_end"}',
    );

    expect(model.errorCode, 'denied');
    expect(model.errorAction, 'test');
    expect(model.errorKey, 'project:fmt');
    expect(model.unavailable, isFalse);
  });

  test('a submit while busy reports the drop and sends nothing', () async {
    final (bridge, client) = await newBridge();
    final model = HooksModel(client, 'a-1');
    addTearDown(model.dispose);

    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json(
        _listReply(items: [_hook()]),
        200,
        const Duration(milliseconds: 40),
      ),
    );
    final first = model.submit(const HooksRequest(action: 'list'));
    final second = model.submit(const HooksRequest(action: 'list'));
    expect(await second, isFalse);
    expect(await first, isTrue);
    expect(bridge.requests, hasLength(1));
  });

  test(
    'a stale list after changed prevents a toggle until refreshed',
    () async {
      final (bridge, client) = await newBridge();
      final model = HooksModel(client, 'a-1');
      addTearDown(model.dispose);

      bridge.reply(
        'POST',
        '/api/agents/a-1/hooks',
        _json(_listReply(revision: 'r1', items: [_hook()])),
      );

      await model.list();
      expect(model.hooks, hasLength(1));
      bridge.reply(
        'POST',
        '/api/agents/a-1/hooks',
        _json({
          'enabled': true,
          'maxContinuations': 1,
          'revision': 'r2',
          'errorCode': 'changed',
          'reason': 'hook configuration changed since it was read',
        }),
      );
      await model.list();
      expect(model.stale, isTrue);
      expect(model.error, contains('changed since it was read'));

      await model.toggle(source: 'project', id: 'fmt', enabled: true);
      expect(bridge.requests, hasLength(2));
      expect(model.stale, isTrue);

      bridge.reply(
        'POST',
        '/api/agents/a-1/hooks',
        _json(
          _listReply(
            revision: 'r2',
            items: [_hook(state: 'enabled')],
          ),
        ),
      );
      await model.list();
      expect(model.stale, isFalse);
      expect(model.listing!.revision, 'r2');

      bridge.reply(
        'POST',
        '/api/agents/a-1/hooks',
        _json(
          _listReply(
            revision: 'r3',
            items: [_hook(state: 'disabled')],
          ),
        ),
      );
      await model.toggle(source: 'project', id: 'fmt', enabled: true);
      expect(bridge.requests, hasLength(4));
      final toggleBody =
          jsonDecode(bridge.requests.last.body) as Map<String, dynamic>;
      expect(toggleBody['action'], 'toggle');
      expect(toggleBody['revision'], 'r2');
    },
  );

  test(
    'a double retry submit issues one call and fills turn and revision',
    () async {
      final (bridge, client) = await newBridge();
      final model = HooksModel(client, 'a-1');
      addTearDown(model.dispose);

      bridge.reply(
        'POST',
        '/api/agents/a-1/hooks',
        _json(
          _listReply(
            revision: 'r1',
            items: [_hook(state: 'enabled')],
          ),
        ),
      );

      await model.list();
      bridge.reply(
        'POST',
        '/api/agents/a-1/hooks',
        _json({
          'enabled': true,
          'maxContinuations': 1,
          'revision': 'r1',
          'activity': <Object?>[],
          'totals': {
            'count': 0,
            'failures': 0,
            'timeouts': 0,
            'subsequentlyVerified': 0,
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
      await model.loadActivity(turnID: 'turn-4');
      bridge.reply(
        'POST',
        '/api/agents/a-1/hooks',
        _json(
          {
            'enabled': true,
            'maxContinuations': 1,
            'revision': 'r1',
            'blockedCompletion': {
              'turnId': 'turn-4',
              'cause': 'hook blocked completion',
              'draft': 'DRAFT',
              'changesKnown': true,
              'canRetry': false,
            },
          },
          200,
          const Duration(milliseconds: 40),
        ),
      );
      final first = model.retry();
      final second = model.retry();
      await Future.wait([first, second]);

      expect(bridge.requests, hasLength(3));
      final retry =
          jsonDecode(bridge.requests.last.body) as Map<String, dynamic>;
      expect(retry['action'], 'retry');
      expect(retry['turnId'], 'turn-4');
      expect(retry['revision'], 'r1');
      expect(model.blockedCompletion!.canRetry, isFalse);
    },
  );

  test('retry refusal keeps the blocked card and its reason', () async {
    final (bridge, client) = await newBridge();
    final model = HooksModel(client, 'a-1');
    addTearDown(model.dispose);

    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json({
        'enabled': true,
        'maxContinuations': 1,
        'revision': 'r1',
        'activity': <Object?>[],
        'totals': {
          'count': 0,
          'failures': 0,
          'timeouts': 0,
          'subsequentlyVerified': 0,
        },
        'blockedCompletion': {
          'turnId': 'turn-1',
          'cause': 'required check failed',
          'changesKnown': true,
          'canRetry': true,
        },
      }),
    );

    await model.loadActivity(turnID: 'turn-1');
    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json({
        'enabled': true,
        'maxContinuations': 1,
        'errorCode': 'busy',
        'reason': 'turn is not retryable now',
      }),
    );
    await model.retry(turnID: 'turn-1');

    expect(model.error, 'turn is not retryable now');
    expect(model.errorCode, 'busy');
    expect(model.blockedCompletion, isNotNull);
    expect(model.blockedCompletion!.cause, 'required check failed');
  });

  test('a test execution error keeps its result and error', () async {
    final (bridge, client) = await newBridge();
    final model = HooksModel(client, 'a-1');
    addTearDown(model.dispose);

    bridge.reply(
      'POST',
      '/api/agents/a-1/hooks',
      _json({
        'enabled': true,
        'maxContinuations': 1,
        'errorCode': 'execution',
        'reason': 'hook exited 2',
        'result': {
          'matched': true,
          'decision': 'pass',
          'category': 'error',
          'exitCode': 2,
          'durationMs': 12,
        },
      }),
    );

    await model.test(
      source: 'project',
      id: 'fmt',
      eventJson: '{"version":1,"event":"turn_end"}',
    );

    expect(model.error, 'hook exited 2');
    expect(model.errorCode, 'execution');
    expect(model.result!.result!.exitCode, 2);
    final body =
        jsonDecode(bridge.requests.single.body) as Map<String, dynamic>;
    expect(body['eventJson'], '{"version":1,"event":"turn_end"}');
  });

  group('ProjectModel folder trust', () {
    Map<String, dynamic> review({
      String fingerprint = 'fp-1',
      String state = 'untrusted',
      bool stale = false,
      List<Map<String, dynamic>>? hooks,
    }) => {
      'project': '/home/u/alpha',
      'daemon': 'unix:/tmp/d.sock',
      'state': state,
      'hasConfig': true,
      'fingerprint': fingerprint,
      'files': [
        {'path': 'AGENTS.md', 'digest': 'a'},
        {'path': '.marshal/config.toml', 'digest': 'b'},
      ],
      'hooks':
          hooks ?? [_hook(id: 'fmt'), _hook(id: 'lint', fingerprint: 'fp-2')],
      'stale': stale,
    };

    ProjectModel model({
      required Future<Map<String, dynamic>> Function() read,
      required Future<Map<String, dynamic>> Function(HookTrustDecision) write,
      Future<ProjectHealth> Function()? readHealth,
    }) => ProjectModel(
      root: '/home/u/alpha',
      name: 'alpha',
      read: () async => ProjectSettingsVersion(
        settings: const ProjectSettings(intake: ProjectIntake()),
        etag: 'v1',
      ),
      write: (settings, etag) async =>
          ProjectSettingsVersion(settings: settings, etag: 'v2'),
      readHealth:
          readHealth ??
          () async => ProjectHealth.fromJson({
            'gateRunnable': 'yes',
            'mirrorFresh': <Object?>[],
            'orphanWorktrees': <Object?>[],
            'trust': 'trusted',
            'verify': {'build': '', 'test': ''},
          }),
      readTrust: read,
      writeTrust: write,
    );

    test('a permanent subset sends one approval and one explicit decline with both fingerprints', () async {
      final sent = <HookTrustDecision>[];
      var healthReads = 0;
      final m = model(
        read: () async => review(),
        write: (answer) async {
          sent.add(answer);
          return review(fingerprint: 'fp-next', state: 'trusted');
        },
        readHealth: () async {
          healthReads++;
          return ProjectHealth.fromJson({
            'gateRunnable': 'yes',
            'mirrorFresh': <Object?>[],
            'orphanWorktrees': <Object?>[],
            'trust': 'trusted',
            'verify': {'build': '', 'test': ''},
          });
        },
      );
      addTearDown(m.dispose);

      await m.loadTrust();
      expect(m.trustHooks.map((h) => h.id), ['fmt', 'lint']);
      expect(m.trustReview!['fingerprint'], 'fp-1');

      await m.decideTrust(true, const [
        HookSelection(
          source: 'project',
          id: 'fmt',
          fingerprint: 'fp-1',
          decision: 'approve',
        ),
        HookSelection(
          source: 'project',
          id: 'lint',
          fingerprint: 'fp-2',
          decision: 'decline',
        ),
      ]);

      expect(sent, hasLength(1));
      expect(sent.single.project, '/home/u/alpha');
      expect(sent.single.daemon, 'unix:/tmp/d.sock');
      expect(sent.single.fingerprint, 'fp-1');
      expect(sent.single.decision, 'trust_permanent');
      expect(sent.single.hookSelections, hasLength(2));
      expect(sent.single.hookSelections!.first.decision, 'approve');
      expect(sent.single.hookSelections!.last.decision, 'decline');
      expect(sent.single.hookSelections!.last.fingerprint, 'fp-2');
      expect(m.trustError, isNull);
      expect(m.trustReview!['fingerprint'], 'fp-next');
      expect(healthReads, 1);
    });

    test('a folder refusal sends no hook selections', () async {
      final sent = <HookTrustDecision>[];
      final m = model(
        read: () async => review(),
        write: (answer) async {
          sent.add(answer);
          return review(state: 'untrusted');
        },
      );
      addTearDown(m.dispose);

      await m.loadTrust();
      await m.decideTrust(false, const [
        HookSelection(
          source: 'project',
          id: 'fmt',
          fingerprint: 'fp-1',
          decision: 'approve',
        ),
      ]);

      expect(sent, hasLength(1));
      expect(sent.single.decision, 'dont_trust');
      expect(sent.single.hookSelections, isNull);
    });

    test(
      'a stale 409 replaces the review and requires fresh choices',
      () async {
        final m = model(
          read: () async => review(),
          write: (answer) async => review(
            fingerprint: 'fp-2',
            stale: true,
            hooks: [_hook(id: 'fmt', fingerprint: 'fp-new')],
          ),
        );
        addTearDown(m.dispose);

        await m.loadTrust();
        await m.decideTrust(true, const [
          HookSelection(
            source: 'project',
            id: 'fmt',
            fingerprint: 'fp-1',
            decision: 'approve',
          ),
        ]);

        expect(m.trustReview!['fingerprint'], 'fp-2');
        expect(m.trustHooks.single.fingerprint, 'fp-new');
        expect(m.trustReview!['stale'], isTrue);
        expect(m.trustError, isNotNull);
      },
    );

    test('a decision before the review is read sends nothing', () async {
      final sent = <HookTrustDecision>[];
      final m = model(
        read: () async => review(),
        write: (answer) async {
          sent.add(answer);
          return review();
        },
      );
      addTearDown(m.dispose);

      await m.decideTrust(true, const []);
      expect(sent, isEmpty);
      expect(m.trustError, isNull);
    });

    test('a second decision while one is in flight is ignored', () async {
      final sent = <HookTrustDecision>[];
      final m = model(
        read: () async => review(),
        write: (answer) async {
          sent.add(answer);
          await Future<void>.delayed(const Duration(milliseconds: 20));
          return review();
        },
      );
      addTearDown(m.dispose);

      await m.loadTrust();
      final first = m.decideTrust(true, const []);
      final second = m.decideTrust(true, const []);
      expect(m.trustBusy, isTrue);
      await Future.wait([first, second]);
      expect(sent, hasLength(1));
      expect(m.trustBusy, isFalse);
    });

    test('a review read failure is absorbed into trustError', () async {
      final m = model(
        read: () async => throw BridgeFailure(500, '{"error":"store locked"}'),
        write: (answer) async => review(),
      );
      addTearDown(m.dispose);

      await m.loadTrust();
      expect(m.trustError, 'store locked');
      expect(m.trustReview, isNull);
      expect(m.trustBusy, isFalse);
    });

    test('a write failure is absorbed into trustError', () async {
      final m = model(
        read: () async => review(),
        write: (answer) async => throw BridgeFailure(
          409,
          '{"error":"this review belongs to another daemon"}',
        ),
      );
      addTearDown(m.dispose);

      await m.loadTrust();
      await m.decideTrust(false, const []);

      expect(m.trustError, 'this review belongs to another daemon');
      expect(m.trustBusy, isFalse);
      expect(m.trustReview!['fingerprint'], 'fp-1');
    });
  });
}
