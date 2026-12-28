import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/model/new_project_model.dart';

import '../support/fake_bridge.dart';
import '../support/sockets.dart';

FakeReply _json(Object body, [int status = 200]) => FakeReply(
  status,
  headers: const {'content-type': 'application/json'},
  body: jsonEncode(body),
);

Map<String, Object?> _creation(
  String state, {
  String kind = 'clone',
  String root = '/home/u/projects/marshal',
  String? progress,
  String? error,
}) => {
  'id': 'np-1',
  'kind': kind,
  'root': root,
  'state': state,
  'startedAt': 1764000000000,
  'progress': ?progress,
  'error': ?error,
};

void main() {
  late FakeBridge bridge;
  late BridgeClient client;

  setUp(() async {
    HttpOverrides.global = null;
    final box = await socketBridge();
    bridge = box.bridge;
    client = BridgeClient(box.transport);
    bridge
      ..reply(
        'GET',
        '/api/projects/new',
        _json({'projectsDir': '/home/u/projects', 'creations': []}),
      )
      ..reply('GET', '/api/credentials', _json([]));
  });

  tearDown(() => bridge.close());

  NewProjectModel modelFor({Map<String, BridgeClient>? clients}) =>
      NewProjectModel(
        clients: clients ?? {'local': client},
        host: 'local',
        poll: Duration.zero,
      );

  Map<String, Object?> posted() => jsonDecode(
    bridge.requests
        .lastWhere((r) => r.method == 'POST' && r.uri == '/api/projects/new')
        .body,
  ) as Map<String, Object?>;

  test('a URL names the folder', () {
    for (final (url, name) in [
      ('https://github.com/acme/marshal.git', 'marshal'),
      ('https://github.com/acme/marshal/', 'marshal'),
      ('git@github.com:acme/marshal.git', 'marshal'),
      ('ssh://git@host:2222/srv/tool.git?x=1', 'tool'),
      ('', ''),
    ]) {
      expect(NewProjectModel.nameFor(url), name, reason: url);
    }
  });

  test('the folder follows the projects folder and the name until it is '
      'edited', () async {
    final model = modelFor();
    await model.load();
    expect(model.projectsDir, '/home/u/projects');
    expect(model.problem, 'Name the project');

    model.selectWay(NewProjectWay.clone);
    model.setUrl('https://github.com/acme/marshal.git');
    expect(model.name, 'marshal');
    expect(model.path, '/home/u/projects/marshal');

    model.setName('marshal-fork');
    model.setUrl('https://github.com/acme/other.git');
    expect(model.name, 'marshal-fork', reason: 'an edited name stays');
    expect(model.path, '/home/u/projects/marshal-fork');

    model.setPath('/srv/code/m');
    model.setName('again');
    expect(model.path, '/srv/code/m', reason: 'an edited folder stays');
    expect(model.problem, isNull);
  });

  test('an existing folder is the person to finish', () async {
    final model = modelFor();
    await model.load();
    model.selectWay(NewProjectWay.existing);
    expect(model.path, '/home/u/projects/');
    expect(
      model.canCreate,
      isFalse,
      reason: 'the projects folder is not itself the project',
    );
    model.setPath('relative/dir');
    expect(model.problem, contains('full path'));
    model.setPath('/home/u/work/tool');
    expect(model.canCreate, isTrue);
  });

  test('a blank project is made at once', () async {
    bridge.reply(
      'POST',
      '/api/projects/new',
      _json(_creation('ready', kind: 'blank', root: '/home/u/projects/fresh')),
    );
    final model = modelFor();
    await model.load();
    model.setName('fresh');

    await model.create();

    expect(posted(), {'kind': 'blank', 'root': '/home/u/projects/fresh'});
    expect(model.created, '/home/u/projects/fresh');
    expect(model.busy, isFalse);
    expect(model.failure, isNull);
  });

  test('a clone is followed until it is ready, with git’s progress', () async {
    bridge
      ..reply('POST', '/api/projects/new', _json(_creation('cloning'), 202))
      ..replyOnce(
        'GET',
        '/api/projects/new/np-1',
        _json(_creation('cloning', progress: 'Receiving objects:  42%')),
      )
      ..reply('GET', '/api/projects/new/np-1', _json(_creation('ready')));
    final model = modelFor();
    await model.load();
    model
      ..selectWay(NewProjectWay.clone)
      ..setUrl('https://github.com/acme/marshal.git')
      ..setBranch('main');
    final progress = <String>[];
    model.addListener(() {
      final line = model.progress;
      if (line != null && !progress.contains(line)) progress.add(line);
    });

    await model.create();

    expect(posted(), {
      'kind': 'clone',
      'root': '/home/u/projects/marshal',
      'url': 'https://github.com/acme/marshal.git',
      'branch': 'main',
    });
    expect(progress, ['Receiving objects:  42%']);
    expect(model.created, '/home/u/projects/marshal');
    expect(model.busy, isFalse);
  });

  test('a failed clone says what git said', () async {
    bridge
      ..reply('POST', '/api/projects/new', _json(_creation('cloning'), 202))
      ..reply(
        'GET',
        '/api/projects/new/np-1',
        _json(
          _creation('failed', error: 'git clone: fatal: repository not found'),
        ),
      );
    final model = modelFor();
    await model.load();
    model
      ..selectWay(NewProjectWay.clone)
      ..setUrl('https://github.com/acme/gone.git');

    await model.create();

    expect(model.failure, 'git clone: fatal: repository not found');
    expect(model.created, isNull);
    expect(model.canCreate, isTrue, reason: 'it can be tried again');
  });

  test('a refusal is the bridge’s words, and what was typed stays', () async {
    bridge.reply(
      'POST',
      '/api/projects/new',
      _json({'error': '/home/u/projects/fresh already has files in it'}, 400),
    );
    final model = modelFor();
    await model.load();
    model.setName('fresh');

    await model.create();

    expect(model.failure, '/home/u/projects/fresh already has files in it');
    expect(model.name, 'fresh');
    expect(model.busy, isFalse);
  });

  test('another host is asked for its own projects folder', () async {
    final other = await socketBridge('other.sock');
    other.bridge.reply(
      'GET',
      '/api/projects/new',
      _json({'projectsDir': '/srv/code', 'creations': []}),
    );
    final model = modelFor(
      clients: {'local': client, 'strix': BridgeClient(other.transport)},
    );
    await model.load();
    model.setName('tool');
    expect(model.path, '/home/u/projects/tool');

    await model.selectHost('strix');

    expect(model.host, 'strix');
    expect(model.path, '/srv/code/tool');
  });

  test('the host’s credentials are read with its projects folder', () async {
    bridge.reply(
      'GET',
      '/api/credentials',
      _json([
        {'id': 'vault-1', 'kind': 'vault', 'ref': 'git/forgejo', 'set': true},
        {
          'id': 'ssh-1',
          'kind': 'ssh',
          'keyPath': '/home/u/.ssh/id',
          'set': false,
        },
      ]),
    );
    final model = modelFor();
    await model.load();

    expect(model.credentials.map((c) => c.id), ['vault-1', 'ssh-1']);
    expect(model.credential, isNull);
    expect(model.credentialsFailure, isNull);
  });

  test('a chosen credential is sent as the clone’s credRef', () async {
    bridge
      ..reply(
        'GET',
        '/api/credentials',
        _json([
          {'id': 'forgejo', 'kind': 'vault', 'ref': 'git/forgejo', 'set': true},
        ]),
      )
      ..reply('POST', '/api/projects/new', _json(_creation('ready'), 202));
    final model = modelFor();
    await model.load();
    model
      ..selectWay(NewProjectWay.clone)
      ..setUrl('https://git.example/acme/tool.git');
    model.selectCredential('forgejo');

    await model.create();

    expect(posted()['credRef'], 'forgejo');
  });

  test('a clone with no credential sends no credRef', () async {
    bridge.reply('POST', '/api/projects/new', _json(_creation('ready'), 202));
    final model = modelFor();
    await model.load();
    model
      ..selectWay(NewProjectWay.clone)
      ..setUrl('https://git.example/acme/tool.git');

    await model.create();

    expect(posted().containsKey('credRef'), isFalse);
  });

  test(
    'selecting a credential the host does not have clears the selection',
    () async {
      bridge.reply(
        'GET',
        '/api/credentials',
        _json([
          {'id': 'forgejo', 'kind': 'vault', 'ref': 'git/forgejo', 'set': true},
        ]),
      );
      final model = modelFor();
      await model.load();
      model.selectCredential('forgejo');
      expect(model.credential, 'forgejo');

      model.selectCredential('nope');
      expect(model.credential, isNull);
    },
  );

  test(
    'switching host forgets the credential and reads the new host’s',
    () async {
      final other = await socketBridge('remote.sock');
      other.bridge
        ..reply(
          'GET',
          '/api/projects/new',
          _json({'projectsDir': '/srv/code', 'creations': []}),
        )
        ..reply(
          'GET',
          '/api/credentials',
          _json([
            {'id': 'remote-key', 'kind': 'ssh', 'keyPath': '/k', 'set': true},
          ]),
        );
      bridge.reply(
        'GET',
        '/api/credentials',
        _json([
          {'id': 'forgejo', 'kind': 'vault', 'ref': 'git/forgejo', 'set': true},
        ]),
      );
      final model = modelFor(
        clients: {'local': client, 'remote': BridgeClient(other.transport)},
      );
      await model.load();
      model.selectCredential('forgejo');
      expect(model.credential, 'forgejo');

      await model.selectHost('remote');

      expect(model.credential, isNull);
      expect(model.credentials.map((c) => c.id), ['remote-key']);
    },
  );

  test(
    'credentials that cannot be read leave the clone on the host’s own git',
    () async {
      bridge.reply(
        'GET',
        '/api/credentials',
        _json({'error': 'vault sealed'}, 502),
      );
      final model = modelFor();
      await model.load();

      expect(model.projectsDir, '/home/u/projects');
      expect(model.credentialsFailure, isNotNull);
      expect(model.credentials, isEmpty);
      expect(model.loadFailure, isNull);
      expect(model.problem, 'Name the project');
    },
  );

  test('an auth refusal says what to do', () {
    expect(
      NewProjectModel.authHint(
        "git clone: fatal: could not read Username for 'https://git.example': "
        'terminal prompts disabled',
        null,
      ),
      contains('git had no credential for this repository'),
    );
    final withCred = NewProjectModel.authHint(
      "git clone: fatal: Authentication failed for "
          "'https://git.example/acme/tool.git/'",
      'forgejo',
    );
    expect(withCred, contains('git refused the credential'));
    expect(withCred, contains('forgejo'));
    expect(
      NewProjectModel.authHint('git clone: fatal: repository not found', null),
      isNull,
    );
  });

  test('the options list the removed projects, and adding one back sends '
      'its folder', () async {
    bridge
      ..reply(
        'GET',
        '/api/projects/new',
        _json({
          'projectsDir': '/home/u/projects',
          'creations': [],
          'removed': [
            {
              'root': '/home/u/projects/kardexis',
              'removedAt': '2026-12-29T09:00:00Z',
              'items': 4,
              'threads': 1,
            },
          ],
        }),
      )
      ..reply(
        'POST',
        '/api/projects/new',
        _json(
          _creation(
            'ready',
            kind: 'existing',
            root: '/home/u/projects/kardexis',
          ),
        ),
      );
    final model = modelFor();
    await model.load();
    expect(model.removed.single.root, '/home/u/projects/kardexis');
    expect(model.removed.single.items, 4);

    await model.addBack('/home/u/projects/kardexis');

    expect(posted(), {
      'kind': 'existing',
      'root': '/home/u/projects/kardexis',
    });
    expect(model.created, '/home/u/projects/kardexis');
    expect(model.removed, isEmpty);
  });

  test('a Studio with no host says so instead of throwing', () async {
    // Discovery can name no host at all — a native app with no daemon, a
    // browser whose daemon lists none — and the sheet still opens. The old
    // `clients.keys.first` threw StateError there and took the screen down.
    final model = NewProjectModel(clients: const {}, host: 'local');

    expect(model.hasHost, isFalse);
    expect(model.host, '');
    expect(model.canCreate, isFalse);

    // Both reads that use a client return without throwing.
    await model.load();
    expect(model.loadFailure, 'No host is available');
    // Create is not offered with no host, so asking does nothing at all.
    await model.create();
    expect(model.failure, isNull);
    expect(model.busy, isFalse);
  });
}
