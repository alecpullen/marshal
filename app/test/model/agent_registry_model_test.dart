import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/agent_registry_model.dart';
import 'package:marshal_app/src/model/agents_model.dart';

import '../support/fake_bridge.dart';
import '../support/sockets.dart';

FakeReply _json(Object body) => FakeReply(
  200,
  headers: const {'content-type': 'application/json'},
  body: jsonEncode(body),
);

const String _archive = 'https://example.invalid/goose.tar.gz';
const String _sum =
    '0123456789abcdef0123456789abcdef0123456789abcdef'
    '0123456789abcdef';

/// The Agents section, with the reveal it was asked for recorded, so a test
/// can see the row the sheet would have opened.
class _RecordingAgents extends AgentsModel {
  _RecordingAgents(super.client);

  final revealed = <String>[];

  @override
  Future<void> reveal(String name) async => revealed.add(name);
}

/// One entry of the registry as the bridge lists it.
RegistryAgent _agent(
  String id,
  String name, {
  String version = '1.2.0',
  String description = '',
  String state = 'installable',
  String archive = _archive,
  String sha256 = _sum,
  String installed = '',
  String previous = '',
  String agent = '',
}) => RegistryAgent(
  id: id,
  name: name,
  version: version,
  description: description,
  state: state,
  archive: archive,
  sha256: sha256,
  installed: installed,
  previous: previous,
  agent: agent,
);

/// One registry answer: the parts a test does not name are empty.
AgentRegistry _registry(
  List<RegistryAgent> agents, {
  int? fetchedAt = 1700000000000,
  String platform = 'linux-x86_64',
  AgentInstall? install,
}) => AgentRegistry(
  source:
      'https://cdn.agentclientprotocol.com/registry/v1/latest/registry.json',
  fetchedAt: fetchedAt,
  platform: platform,
  agents: agents,
  install: install,
);

AgentInstall _install(
  String state, {
  String id = 'goose',
  String version = '1.2.0',
  int received = 0,
  int? total,
  String agent = '',
  String error = '',
}) => AgentInstall(
  id: id,
  version: version,
  state: state,
  received: received,
  total: total,
  agent: agent,
  error: error,
);

void main() {
  late FakeBridge bridge;
  late BridgeClient client;
  late AgentRegistryModel model;

  setUp(() async {
    // flutter_test's binding answers every HttpClient with 400; the fake
    // bridge is on this machine, so the real client is wanted back.
    HttpOverrides.global = null;
    final box = await socketBridge();
    bridge = box.bridge;
    client = BridgeClient(box.transport);
    // A second is what the app reads at; the tests read far faster.
    model = AgentRegistryModel(
      client,
      pollInterval: const Duration(milliseconds: 10),
    );
    addTearDown(model.dispose);
  });

  /// Every request the bridge received, by method and path.
  List<String> requests() => [
    for (final request in bridge.requests) '${request.method} ${request.uri}',
  ];

  /// The requests that install something, or fetch a registry.
  List<RecordedRequest> installs() => [
    for (final request in bridge.requests)
      if (request.method == 'POST' &&
          request.uri == '/api/external-agents/registry/install')
        request,
  ];

  List<RecordedRequest> fetches() => [
    for (final request in bridge.requests)
      if (request.method == 'POST' &&
          request.uri == '/api/external-agents/registry/fetch')
        request,
  ];

  List<RecordedRequest> progressReads() => [
    for (final request in bridge.requests)
      if (request.method == 'GET' &&
          request.uri == '/api/external-agents/registry/install')
        request,
  ];

  test('opening the sheet sends no fetch', () async {
    bridge.reply(
      'GET',
      '/api/external-agents/registry',
      _json(_registry([_agent('goose', 'Goose')])),
    );

    await model.open();

    // The cache answered, and nothing went to the network for a new one.
    expect(fetches(), isEmpty);
    expect(requests(), ['GET /api/external-agents/registry']);
    expect(model.rows.single.id, 'goose');
    expect(model.fetched, isTrue);
  });

  test('an empty cache is shown, and only a person fetches', () async {
    bridge.reply(
      'GET',
      '/api/external-agents/registry',
      _json(_registry(const [], fetchedAt: null)),
    );
    bridge.reply(
      'POST',
      '/api/external-agents/registry/fetch',
      _json(_registry([_agent('goose', 'Goose')])),
    );

    await model.open();
    expect(model.fetched, isFalse);
    expect(model.rows, isEmpty);
    expect(fetches(), isEmpty);

    // The press on `Show the registry`.
    await model.fetch();

    expect(fetches(), hasLength(1));
    expect(model.fetched, isTrue);
    expect(model.rows.single.id, 'goose');
  });

  test('installable agents come before the rest', () async {
    bridge.reply(
      'GET',
      '/api/external-agents/registry',
      _json(
        _registry([
          _agent('zulu', 'Zulu', state: 'no_build'),
          _agent('beta', 'Beta', state: 'installable'),
          _agent('zebra', 'Zebra', state: 'installed', installed: '1.2.0'),
          _agent('alpha', 'Alpha', state: 'update', installed: '1.1.0'),
          _agent('mike', 'Mike', state: 'by_hand'),
        ]),
      ),
    );

    await model.open();

    // Installed and updatable first, then installable, then the rest, each
    // by name.
    expect(model.rows.map((row) => row.id), [
      'alpha',
      'zebra',
      'beta',
      'mike',
      'zulu',
    ]);
  });

  test(
    'rows are filtered by words in the name, the id and the description',
    () async {
      bridge.reply(
        'GET',
        '/api/external-agents/registry',
        _json(
          _registry([
            _agent('goose', 'Goose', description: 'A general agent'),
            _agent('gemini', 'Gemini CLI', description: 'Google'),
            _agent('codex', 'Codex', description: 'A coding agent'),
          ]),
        ),
      );

      await model.open();

      // The name.
      model.query = 'gemini';
      expect(model.rows.map((row) => row.id), ['gemini']);

      // The id.
      model.query = 'codex';
      expect(model.rows.map((row) => row.id), ['codex']);

      // The description.
      model.query = 'general';
      expect(model.rows.map((row) => row.id), ['goose']);

      // Every word has to be there.
      model.query = 'goose coding';
      expect(model.rows, isEmpty);
      expect(model.empty, isTrue);

      model.query = '';
      expect(model.rows, hasLength(3));
    },
  );

  test('Can be installed here keeps the installable ones alone', () async {
    bridge.reply(
      'GET',
      '/api/external-agents/registry',
      _json(
        _registry([
          _agent('goose', 'Goose', state: 'installable'),
          _agent('alpha', 'Alpha', state: 'update', installed: '1.0.0'),
          _agent('mike', 'Mike', state: 'by_hand'),
          _agent('zulu', 'Zulu', state: 'no_checksum'),
        ]),
      ),
    );

    await model.open();
    model.filter = RegistryFilter.installable;

    // An update can be installed here too.
    expect(model.rows.map((row) => row.id), ['alpha', 'goose']);
  });

  test('an install sends what was shown', () async {
    bridge.reply(
      'GET',
      '/api/external-agents/registry',
      _json(
        _registry([_agent('goose', 'Goose', version: '1.2.0', sha256: _sum)]),
      ),
    );
    bridge.reply(
      'POST',
      '/api/external-agents/registry/install',
      _json(_install('downloading')),
    );
    bridge.reply(
      'GET',
      '/api/external-agents/registry/install',
      _json(_install('downloading', received: 12, total: 40)),
    );

    await model.open();
    // The sheet stays open while it installs, so the progress is read.
    await model.install(model.rows.single);

    final sent = installs();
    expect(sent, hasLength(1));
    expect(jsonDecode(sent.single.body), {
      'id': 'goose',
      'version': '1.2.0',
      'archive': _archive,
      'sha256': _sum,
    });
    expect(model.progress?.state, 'downloading');
  });

  test('a changed registry is shown again and not sent', () async {
    bridge.reply(
      'GET',
      '/api/external-agents/registry',
      _json(_registry([_agent('goose', 'Goose', version: '1.2.0')])),
    );
    bridge.reply(
      'POST',
      '/api/external-agents/registry/install',
      const FakeReply(
        409,
        body:
            '{"error":"the registry changed since it was shown",'
            '"code":"registry_changed"}',
      ),
    );
    bridge.reply(
      'POST',
      '/api/external-agents/registry/fetch',
      _json(
        _registry([
          _agent('goose', 'Goose', version: '1.3.0', sha256: _sum),
          _agent('other', 'Other'),
        ]),
      ),
    );

    await model.open();
    final read = model.rows.firstWhere((row) => row.id == 'goose');
    model.select(read);
    await model.install(read);

    // Nothing was sent again, the registry was fetched, and the same agent
    // is still the one the sheet is on — at its new version.
    expect(installs(), hasLength(1));
    expect(fetches(), hasLength(1));
    expect(model.notice, AgentRegistryModel.changedMessage);
    expect(model.selected?.id, 'goose');
    expect(model.selected?.version, '1.3.0');
    expect(model.progress, isNull);
  });

  test('a lost answer is read and not sent again', () async {
    bridge.reply(
      'GET',
      '/api/external-agents/registry',
      _json(_registry([_agent('goose', 'Goose')])),
    );
    // The install ran, and its answer never came back: the bridge failed
    // after it had the request.
    bridge.reply(
      'POST',
      '/api/external-agents/registry/install',
      const FakeReply(502, body: '{"error":"the child went away"}'),
    );
    bridge.reply(
      'GET',
      '/api/external-agents/registry/install',
      _json(_install('unpacking', received: 40, total: 40)),
    );

    await model.open();
    await model.install(model.rows.single);

    // The one request, then progress reads: never a second send.
    expect(installs(), hasLength(1));
    expect(progressReads(), isNotEmpty);
    expect(model.progress?.state, 'unpacking');
  });

  test('a running install is picked up', () async {
    bridge.reply(
      'GET',
      '/api/external-agents/registry',
      _json(
        _registry([
          _agent('goose', 'Goose'),
        ], install: _install('downloading', received: 1, total: 4)),
      ),
    );
    bridge.reply(
      'GET',
      '/api/external-agents/registry/install',
      _json(_install('done', received: 4, total: 4, agent: 'goose')),
    );

    await model.open();

    expect(model.progress?.state, 'downloading');

    // The next read is the progress the daemon has now.
    await _until(() => model.progress?.done ?? false);
    expect(progressReads(), isNotEmpty);
  });

  test('a closed sheet stops reading', () async {
    bridge.reply(
      'GET',
      '/api/external-agents/registry',
      _json(
        _registry([
          _agent('goose', 'Goose'),
        ], install: _install('downloading', received: 1, total: 4)),
      ),
    );
    bridge.reply(
      'GET',
      '/api/external-agents/registry/install',
      _json(_install('downloading', received: 1, total: 4)),
    );

    await model.open();
    await _until(() => progressReads().isNotEmpty);

    model.close();
    final before = progressReads().length;
    expect(before, greaterThan(0));

    // A read already sent when the sheet closed may still land: let it,
    // then prove the timer stopped with the sheet by waiting out several
    // poll intervals and finding no further read.
    await Future<void>.delayed(const Duration(milliseconds: 30));
    final settled = progressReads().length;
    await Future<void>.delayed(const Duration(milliseconds: 120));
    expect(progressReads(), hasLength(settled));
  });

  test('a failure keeps the sheet open with the bridge words', () async {
    bridge.reply(
      'GET',
      '/api/external-agents/registry',
      _json(_registry([_agent('goose', 'Goose')])),
    );
    bridge.reply(
      'POST',
      '/api/external-agents/registry/install',
      _json(_install('downloading')),
    );
    bridge.reply(
      'GET',
      '/api/external-agents/registry/install',
      _json(
        _install(
          'failed',
          error: 'the download is not the one that was confirmed',
        ),
      ),
    );

    await model.open();
    await model.install(model.rows.single);
    await _until(() => model.progress?.failed ?? false);

    expect(model.visible, isTrue);
    expect(
      model.progress?.error,
      'the download is not the one that was confirmed',
    );
  });

  test('a done install reloads the agents and opens its row', () async {
    final agents = AgentsModel(client);
    model = AgentRegistryModel(
      client,
      agents: agents,
      pollInterval: const Duration(milliseconds: 10),
    );
    addTearDown(model.dispose);
    bridge
      ..reply(
        'GET',
        '/api/external-agents/registry',
        _json(_registry([_agent('goose', 'Goose')])),
      )
      ..reply(
        'GET',
        '/api/external-agents',
        _json(
          ExternalAgents(
            agents: {
              'goose': ExternalAgent(
                command: '/data/agents/goose/1.2.0/goose-acp',
                title: 'Goose',
                label: 'Goose',
                plans: false,
              ),
            },
            detected: const [],
            projects: const [],
            keyStore: 'keychain',
          ).toJson(),
        ),
      )
      ..reply(
        'POST',
        '/api/external-agents/registry/install',
        _json(_install('downloading')),
      )
      ..reply(
        'GET',
        '/api/external-agents/registry/install',
        _json(_install('done', agent: 'goose')),
      );

    await model.open();
    await model.install(model.rows.single);
    await _until(() => agents.editing != null);

    expect(agents.editing?.id, 'goose');
    expect(agents.editing?.title, 'Goose');
  });

  test('a done install met at open opens its row once', () async {
    final agents = _RecordingAgents(client);
    model = AgentRegistryModel(
      client,
      agents: agents,
      pollInterval: const Duration(milliseconds: 10),
    );
    addTearDown(model.dispose);
    final answer = _json(
      _registry([
        _agent(
          'goose',
          'Goose',
          state: 'installed',
          installed: '1.2.0',
          agent: 'goose',
        ),
      ], install: _install('done', agent: 'goose')),
    );
    bridge
      ..reply('GET', '/api/external-agents/registry', answer)
      ..reply('POST', '/api/external-agents/registry/fetch', answer);

    // The install had already finished when the sheet was opened: its
    // completion came in the read's answer, not in a progress read.
    await model.open();
    await _until(() => agents.revealed.isNotEmpty);
    expect(agents.revealed, ['goose']);

    // Refresh answers with the same done install: nothing is opened twice.
    await model.fetch();
    await Future<void>.delayed(const Duration(milliseconds: 60));
    expect(agents.revealed, ['goose']);
  });

  test('a done install reads the registry again', () async {
    bridge
      ..reply(
        'GET',
        '/api/external-agents/registry',
        _json(_registry([_agent('goose', 'Goose', version: '1.2.0')])),
      )
      ..reply(
        'POST',
        '/api/external-agents/registry/install',
        _json(_install('downloading')),
      )
      ..reply(
        'GET',
        '/api/external-agents/registry/install',
        _json(_install('done', agent: 'goose')),
      );

    await model.open();
    final shown = model.rows.single;
    expect(shown.value, 'Install');

    // The install lands, and this machine's registry now holds the row it
    // made: the sheet reads it again rather than waiting for Refresh.
    bridge.replyOnce(
      'GET',
      '/api/external-agents/registry',
      _json(
        _registry([
          _agent(
            'goose',
            'Goose',
            version: '1.2.0',
            state: 'installed',
            installed: '1.2.0',
            agent: 'goose',
          ),
        ]),
      ),
    );
    await model.install(shown);
    await _until(() => model.rows.single.state == RegistryRowState.installed);

    expect(model.rows.single.value, 'Installed 1.2.0');
    expect(
      requests().where((r) => r == 'GET /api/external-agents/registry'),
      hasLength(2),
    );
  });

  test('going back sends the agent and reads both lists again', () async {
    final agents = AgentsModel(client);
    model = AgentRegistryModel(
      client,
      agents: agents,
      pollInterval: const Duration(milliseconds: 10),
    );
    addTearDown(model.dispose);
    bridge
      ..reply(
        'GET',
        '/api/external-agents/registry',
        _json(
          _registry([
            _agent(
              'goose',
              'Goose',
              version: '1.2.0',
              state: 'installed',
              installed: '1.2.0',
              previous: '1.1.0',
              agent: 'goose',
            ),
          ]),
        ),
      )
      ..reply(
        'GET',
        '/api/external-agents',
        _json(
          ExternalAgents(
            agents: {
              'goose': ExternalAgent(
                command: '/data/agents/goose/1.2.0/goose-acp',
                title: 'Goose',
                label: 'Goose',
                version: '1.2.0',
                plans: false,
              ),
            },
            detected: const [],
            projects: const [],
            keyStore: 'keychain',
          ).toJson(),
        ),
      )
      ..reply(
        'POST',
        '/api/external-agents/registry/rollback',
        const FakeReply(200),
      );

    await model.open();
    // The registry's read rows are the only thing that knows the version
    // before this one.
    expect(model.previousFor('goose'), '1.1.0');
    expect(model.previousFor('other'), isEmpty);

    await model.rollback('goose');

    final sent = [
      for (final request in bridge.requests)
        if (request.method == 'POST' &&
            request.uri == '/api/external-agents/registry/rollback')
          request,
    ];
    expect(sent, hasLength(1));
    expect(jsonDecode(sent.single.body), {'agent': 'goose'});
    expect(model.rollingBack, isFalse);
    expect(model.rollbackError, isEmpty);
    // Both lists were read again: the registry's versions, and the section's
    // row, which says the version now in use.
    expect(
      requests().where((r) => r == 'GET /api/external-agents/registry'),
      hasLength(2),
    );
    expect(requests(), contains('GET /api/external-agents'));
    expect(agents.items.single.value, 'Installed 1.2.0');
  });

  test('a refused rollback keeps the bridge words', () async {
    bridge
      ..reply(
        'GET',
        '/api/external-agents/registry',
        _json(
          _registry([
            _agent(
              'goose',
              'Goose',
              state: 'installed',
              installed: '1.2.0',
              previous: '1.1.0',
              agent: 'goose',
            ),
          ]),
        ),
      )
      ..reply(
        'POST',
        '/api/external-agents/registry/rollback',
        const FakeReply(
          409,
          body: '{"error":"the version before this one was removed"}',
        ),
      );

    await model.open();
    final before = requests().length;
    await model.rollback('goose');

    expect(model.rollingBack, isFalse);
    expect(model.rollbackError, 'the version before this one was removed');
    // The request itself, and nothing read again: there is nothing to say it
    // worked.
    expect(requests(), hasLength(before + 1));
  });

  test('a 501 is the section unavailable, not an error', () async {
    bridge.reply(
      'GET',
      '/api/external-agents/registry',
      const FakeReply(501, body: '{"error":"unsupported method"}'),
    );

    await model.open();

    expect(model.unavailable, isTrue);
    expect(model.error, isNull);
  });

  test('a failed fetch keeps the rows and says so', () async {
    bridge.reply(
      'GET',
      '/api/external-agents/registry',
      _json(_registry([_agent('goose', 'Goose')])),
    );
    bridge.reply(
      'POST',
      '/api/external-agents/registry/fetch',
      const FakeReply(502, body: '{"error":"the registry refused"}'),
    );

    await model.open();
    await model.fetch();

    expect(model.rows, hasLength(1));
    expect(model.error, 'the registry refused');
    expect(model.stale, isTrue);
  });

  test('a fixture holds its rows, its install and its states', () async {
    final fixture = AgentRegistryModel.fixture(
      [
        const RegistryRow(
          id: 'goose',
          name: 'Goose',
          version: '1.2.0',
          state: RegistryRowState.installable,
          archive: _archive,
          sha256: _sum,
        ),
      ],
      install: const RegistryInstall(
        id: 'goose',
        version: '1.2.0',
        state: 'downloading',
        received: 1,
        total: 4,
      ),
    );
    addTearDown(fixture.dispose);

    expect(fixture.rows.single.id, 'goose');
    expect(fixture.rows.single.value, 'Install');
    expect(fixture.fetched, isTrue);
    expect(fixture.progress?.label, 'Downloading');
    expect(fixture.progress?.fraction, 0.25);

    final empty = AgentRegistryModel.fixture(const []);
    addTearDown(empty.dispose);
    expect(empty.fetched, isFalse);
    expect(empty.empty, isFalse);
  });
}

/// Waits for [done], so a test that starts a timer reads its answer rather
/// than guessing at a delay.
Future<void> _until(bool Function() done) async {
  final deadline = DateTime.now().add(const Duration(seconds: 5));
  while (!done()) {
    if (DateTime.now().isAfter(deadline)) {
      fail('the condition never came true');
    }
    await Future<void>.delayed(const Duration(milliseconds: 5));
  }
}
