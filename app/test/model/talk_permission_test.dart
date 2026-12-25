import 'dart:async';
import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/talk_desk.dart';
import 'package:marshal_app/src/model/talk_permission.dart';
import 'package:marshal_app/src/model/threads_model.dart';

import '../support/fake_bridge.dart';
import 'support.dart';

String _refusal({
  String agent = 'Claude',
  List<String> projects = const ['/home/u/alpha'],
}) => jsonEncode({
  'error': '$agent may not run in ${projects.first} yet.',
  'code': 'agent_not_allowed',
  'agent': agent,
  'projects': projects,
});

Thread _thread({String id = 't-1'}) => Thread(
  id: id,
  title: 'Export to CSV',
  projectIDs: const [],
  state: ThreadState.threadIdle,
  line: 'Waiting for your reply',
  revision: 1,
  createdAt: '2026-11-17T04:00:00Z',
  activeAt: '2026-11-17T04:00:00Z',
);

Future<(ModelFixture, FakeBridge)> _start() async {
  final fixture = await ModelFixture.start([
    FixtureHost(name: 'local', projects: [project('/home/u/alpha')]),
  ]);
  await fixture.refresh();
  return (fixture, fixture.bridges['local']!);
}

Future<void> _until(bool Function() check) async {
  final end = DateTime.now().add(const Duration(seconds: 5));
  while (!check()) {
    if (DateTime.now().isAfter(end)) fail('timed out waiting for the question');
    await Future<void>.delayed(const Duration(milliseconds: 5));
  }
}

BridgeFailure _refused({
  String agent = 'Claude',
  List<String> projects = const ['/home/u/alpha'],
}) => BridgeFailure(
  403,
  'refused',
  code: 'agent_not_allowed',
  agent: agent,
  projects: projects,
);

void main() {
  test('allowing sends the same message again', () async {
    final (fixture, bridge) = await _start();
    bridge
      ..replyOnce(
        'POST',
        '/api/threads',
        FakeReply(
          403,
          body: _refusal(projects: const ['/home/u/alpha', '/home/u/beta']),
        ),
      )
      ..reply(
        'POST',
        '/api/threads',
        FakeReply(201, body: jsonEncode(_thread().toJson())),
      )
      ..reply('PUT', '/api/external-agents/projects', const FakeReply(200));
    final desk = TalkDesk(store: fixture.store, clientFor: fixture.clientFor);
    addTearDown(desk.dispose);
    final box = desk.blank;
    final sending = box.send('Export to CSV');
    await _until(() => desk.startPermission.asking != null);
    expect(desk.startPermission.asking?.agent, 'Claude');
    await desk.startPermission.allow();
    await sending;

    final posts = bridge.requests
        .where((r) => r.method == 'POST' && r.uri == '/api/threads')
        .toList();
    expect(posts, hasLength(2));
    final first = jsonDecode(posts[0].body) as Map<String, dynamic>;
    final second = jsonDecode(posts[1].body) as Map<String, dynamic>;
    expect(
      (first['message'] as Map)['requestId'],
      (second['message'] as Map)['requestId'],
    );
    expect((second['message'] as Map)['text'], 'Export to CSV');
    final allows = bridge.requests
        .where(
          (r) => r.method == 'PUT' && r.uri == '/api/external-agents/projects',
        )
        .toList();
    expect(allows, hasLength(2));
    expect(
      [for (final allow in allows) (jsonDecode(allow.body) as Map)['root']],
      ['/home/u/alpha', '/home/u/beta'],
    );
    expect(box.failure, isNull);
  });

  test('Not now sends nothing and says so', () async {
    final (fixture, bridge) = await _start();
    bridge.reply('POST', '/api/threads', FakeReply(403, body: _refusal()));
    final desk = TalkDesk(store: fixture.store, clientFor: fixture.clientFor);
    addTearDown(desk.dispose);
    final box = desk.blank;
    final sending = box.send('Export to CSV');
    await _until(() => desk.startPermission.asking != null);
    desk.startPermission.decline();
    await sending;

    expect(box.failure, 'Not sent. Claude is not allowed in alpha yet.');
    expect(
      bridge.requests.where(
        (r) => r.method == 'POST' && r.uri == '/api/threads',
      ),
      hasLength(1),
    );
    expect(bridge.requests.where((r) => r.method == 'PUT'), isEmpty);
  });

  test('a project that cannot be allowed says why and sends nothing', () async {
    var sends = 0;
    final permission = TalkPermission(
      (host, root) async =>
          throw BridgeFailure(500, 'The trust store is full.'),
    );
    addTearDown(permission.dispose);
    final future = permission.guard('local', () async {
      sends++;
      throw _refused();
    });
    final expectation = expectLater(
      future,
      throwsA(
        isA<TalkRefusal>().having(
          (refusal) => refusal.words,
          'words',
          'The trust store is full.',
        ),
      ),
    );
    await _until(() => permission.asking != null);
    await permission.allow();
    await expectation;
    expect(sends, 1);
    expect(permission.asking, isNull);
  });

  test('a second refusal is not asked again', () async {
    var sends = 0;
    final permission = TalkPermission((host, root) async {});
    addTearDown(permission.dispose);
    final future = permission.guard('local', () async {
      sends++;
      throw _refused();
    });
    final expectation = expectLater(future, throwsA(isA<BridgeFailure>()));
    await _until(() => permission.asking != null);
    await permission.allow();
    await expectation;
    expect(sends, 2);
    expect(permission.asking, isNull);
  });

  test('another failure is not a question', () async {
    var sends = 0;
    final permission = TalkPermission((host, root) async {});
    addTearDown(permission.dispose);
    final future = permission.guard('local', () async {
      sends++;
      throw BridgeFailure(409, 'closed');
    });
    final expectation = expectLater(
      future,
      throwsA(
        isA<BridgeFailure>().having((failure) => failure.status, 'status', 409),
      ),
    );
    await expectation;
    expect(sends, 1);
    expect(permission.asking, isNull);
  });

  test('resend asks too', () async {
    final (fixture, bridge) = await _start();
    bridge
      ..replyOnce(
        'POST',
        '/api/threads/t-1/resend',
        FakeReply(403, body: _refusal()),
      )
      ..reply(
        'POST',
        '/api/threads/t-1/resend',
        FakeReply(200, body: jsonEncode(_thread().toJson())),
      )
      ..reply('PUT', '/api/external-agents/projects', const FakeReply(200));
    final desk = TalkDesk(store: fixture.store, clientFor: fixture.clientFor);
    addTearDown(desk.dispose);
    final sending = desk.resend('local', 't-1');
    await _until(() => desk.permissionFor('local', 't-1').asking != null);
    await desk.permissionFor('local', 't-1').allow();
    await sending;

    final resends = bridge.requests
        .where((r) => r.method == 'POST' && r.uri == '/api/threads/t-1/resend')
        .toList();
    expect(resends, hasLength(2));
    final first = jsonDecode(resends[0].body) as Map<String, dynamic>;
    final second = jsonDecode(resends[1].body) as Map<String, dynamic>;
    expect(first['requestId'], isNot(second['requestId']));
    expect(
      bridge.requests
          .where(
            (r) =>
                r.method == 'PUT' && r.uri == '/api/external-agents/projects',
          )
          .toList(),
      hasLength(1),
    );
  });

  test('a second ask answers the first with Not now', () async {
    final permission = TalkPermission((host, root) async {});
    addTearDown(permission.dispose);
    final first = permission.guard('local', () async => throw _refused());
    final firstExpectation = expectLater(
      first,
      throwsA(
        isA<TalkRefusal>().having(
          (refusal) => refusal.words,
          'words',
          'Not sent. Claude is not allowed in alpha yet.',
        ),
      ),
    );
    await _until(() => permission.asking != null);
    final second = permission.guard(
      'local',
      () async => throw _refused(projects: const ['/home/u/beta']),
    );
    await firstExpectation;
    await _until(() => permission.asking?.projects.first == '/home/u/beta');
    permission.decline();
    await expectLater(second, throwsA(isA<TalkRefusal>()));
  });

  test('dispose while allowing stops the loop and answers Not now', () async {
    final allowed = <String>[];
    final gate = Completer<void>();
    final permission = TalkPermission((host, root) async {
      allowed.add(root);
      await gate.future;
    });
    final future = permission.guard(
      'local',
      () async =>
          throw _refused(projects: const ['/home/u/alpha', '/home/u/beta']),
    );
    final expectation = expectLater(future, throwsA(isA<TalkRefusal>()));
    await _until(() => permission.asking != null);
    final allowing = permission.allow();
    await _until(() => allowed.isNotEmpty);
    expect(permission.allowing, isTrue);
    permission.decline();
    expect(permission.asking, isNotNull);
    permission.dispose();
    gate.complete();
    await allowing;
    await expectation;
    expect(allowed, ['/home/u/alpha']);
  });

  test('a stale allow does not clear a newer question\'s allowing', () async {
    final calls = <String>[];
    final firstGate = Completer<void>();
    final secondGate = Completer<void>();
    final permission = TalkPermission((host, root) async {
      calls.add(root);
      await (root == '/home/u/alpha' ? firstGate : secondGate).future;
    });
    addTearDown(permission.dispose);
    var firstSends = 0;
    final firstGuard = permission.guard('local', () async {
      firstSends++;
      throw _refused();
    });
    final firstExpectation = expectLater(
      firstGuard,
      throwsA(isA<TalkRefusal>()),
    );
    await _until(() => permission.asking != null);
    final firstAllow = permission.allow();
    await _until(() => calls.isNotEmpty);

    var secondSends = 0;
    final secondGuard = permission.guard('local', () async {
      secondSends++;
      if (secondSends == 1) {
        throw _refused(projects: const ['/home/u/beta']);
      }
      return 'sent';
    });
    await _until(() => permission.asking?.projects.first == '/home/u/beta');
    await firstExpectation;

    final secondAllow = permission.allow();
    await _until(() => calls.length == 2);
    expect(permission.allowing, isTrue);

    firstGate.complete();
    await firstAllow;
    expect(permission.allowing, isTrue);
    expect(permission.asking?.projects, ['/home/u/beta']);
    await permission.allow();
    expect(calls, ['/home/u/alpha', '/home/u/beta']);

    secondGate.complete();
    await secondAllow;
    expect(await secondGuard, 'sent');
    expect(permission.allowing, isFalse);
    expect(permission.asking, isNull);
    expect(firstSends, 1);
    expect(secondSends, 2);
  });

  test('a refusal after dispose fails the send instead of hanging', () async {
    final permission = TalkPermission((host, root) async {});
    final future = permission.guard('local', () async => throw _refused());
    permission.dispose();
    await expectLater(
      future,
      throwsA(
        isA<TalkRefusal>().having(
          (refusal) => refusal.words,
          'words',
          'Not sent. Claude is not allowed in alpha yet.',
        ),
      ),
    );
  });
}
