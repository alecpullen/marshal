import 'dart:convert';
import 'dart:io';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/agents_model.dart';
import 'package:marshal_app/src/model/section_model.dart';

import '../support/fake_bridge.dart';
import '../support/sockets.dart';

FakeReply _json(Object body) => FakeReply(
  200,
  headers: const {'content-type': 'application/json'},
  body: jsonEncode(body),
);

/// The answer one test writes: every part it does not name is empty.
ExternalAgents _answer({
  Map<String, ExternalAgent> agents = const {},
  List<DetectedAgent> detected = const [],
  List<String> projects = const [],
  String keyStore = 'keychain',
}) => ExternalAgents(
  agents: agents,
  detected: detected,
  projects: projects,
  keyStore: keyStore,
);

ExternalAgent _configured(
  String title, {
  String command = 'agent-acp',
  List<String> args = const [],
  String? label,
  String? problem,
  List<String> envPass = const [],
  List<String> envNames = const [],
  List<String> secrets = const [],
  List<String> keys = const [],
  String signIn = '',
  String version = '',
  bool changed = false,
  bool plans = false,
  String? accountOf,
  String? person,
}) => ExternalAgent(
  plans: plans,
  label: label,
  accountOf: accountOf,
  person: person,
  command: command,
  args: args,
  envPass: envPass,
  envNames: envNames,
  secrets: secrets,
  keys: keys,
  askMode: 'plan',
  actMode: 'default',
  title: title,
  signIn: signIn,
  problem: problem,
  version: version.isEmpty ? null : version,
  changed: changed ? true : null,
);

DetectedAgent _detected(
  String id,
  String title, {
  String command = 'agent-acp',
  bool installed = true,
  List<String> missing = const [],
  List<String> keys = const [],
}) => DetectedAgent(
  id: id,
  title: title,
  command: command,
  installed: installed,
  missing: missing,
  keys: keys,
  signIn: 'agent',
);

/// Every word a row says, so a test can prove a value is nowhere in it.
List<String> _words(AgentRow row) => [
  row.id,
  row.title,
  row.description,
  row.value ?? '',
  row.commandLine,
  row.envPass,
  row.program,
  row.programEnv,
  row.askMode,
  row.actMode,
  row.signIn ?? '',
  row.docs ?? '',
  row.problem ?? '',
  ...row.envNames,
  ...row.secrets,
  ...row.keys,
];

void main() {
  late FakeBridge bridge;
  late BridgeClient client;
  late AgentsModel model;

  setUp(() async {
    // flutter_test's binding answers every HttpClient with 400; the fake
    // bridge is on this machine, so the real client is wanted back.
    HttpOverrides.global = null;
    final box = await socketBridge();
    bridge = box.bridge;
    client = BridgeClient(box.transport);
    model = AgentsModel(client);
  });

  /// The writes a test does not care about, answered with nothing.
  void serveWrites() {
    bridge
      ..reply('PUT', '/api/external-agents', const FakeReply(200))
      ..reply('PUT', '/api/external-agents/projects', const FakeReply(200))
      ..reply(
        'PUT',
        '/api/external-agents/alpha/secrets/GEMINI_API_KEY',
        const FakeReply(200),
      )
      ..reply(
        'DELETE',
        '/api/external-agents/alpha/secrets/GEMINI_API_KEY',
        const FakeReply(200),
      );
  }

  /// The writes the bridge received, by method and path.
  List<RecordedRequest> writes() => [
    for (final request in bridge.requests)
      if (request.method != 'GET') request,
  ];

  test(
    'the rows are the agents held, the ones found, then the projects',
    () async {
      bridge.reply(
        'GET',
        '/api/external-agents',
        _json(
          _answer(
            agents: {
              'zeta': _configured('Zeta', label: 'Zed'),
              'alpha': _configured('Alpha', args: ['--acp']),
            },
            detected: [
              _detected('codex', 'Codex'),
              _detected('gemini', 'Gemini CLI', command: 'gemini'),
            ],
            projects: const ['/home/u/beta', '/home/u/alpha'],
          ).toJson(),
        ),
      );

      await model.load();

      expect(model.items.map((row) => row.kind), [
        AgentRowKind.configured,
        AgentRowKind.configured,
        AgentRowKind.detected,
        AgentRowKind.detected,
        AgentRowKind.project,
        AgentRowKind.project,
      ]);
      // Configured by title, found in the order sent, projects by path.
      expect(model.items.map((row) => row.id), [
        'alpha',
        'zeta',
        'codex',
        'gemini',
        '/home/u/alpha',
        '/home/u/beta',
      ]);
    },
  );

  test(
    'a configured agent says its problem, or else its command line',
    () async {
      bridge.reply(
        'GET',
        '/api/external-agents',
        _json(
          _answer(
            agents: {
              'alpha': _configured('Alpha', args: ['--acp']),
              'beta': _configured(
                'Beta',
                command: 'beta-acp',
                problem: 'beta-acp is not on this machine',
              ),
            },
          ).toJson(),
        ),
      );

      await model.load();

      final alpha = model.items.firstWhere((row) => row.id == 'alpha');
      expect(alpha.description, 'agent-acp --acp');
      expect(alpha.value, 'Ready');
      expect(alpha.problem, isNull);

      final beta = model.items.firstWhere((row) => row.id == 'beta');
      expect(beta.description, 'beta-acp is not on this machine');
      expect(beta.value, 'Needs attention');
    },
  );

  test('an installed agent says its version, and that its program changed', () async {
    bridge.reply(
      'GET',
      '/api/external-agents',
      _json(
        _answer(
          agents: {
            'goose': _configured('Goose', version: '1.2.0', changed: true),
          },
        ).toJson(),
      ),
    );

    await model.load();

    // An agent Marshal installed says which version it put there, and that
    // the program is no longer the one it unpacked (plan 3, task 6).
    final goose = model.items.single;
    expect(goose.version, '1.2.0');
    expect(goose.changed, isTrue);
    expect(goose.value, 'Installed 1.2.0');
    // An edit keeps both, so the detail goes on saying them while it is typed.
    expect(goose.copyWith(title: 'Goose CLI').version, '1.2.0');
    expect(goose.copyWith(title: 'Goose CLI').changed, isTrue);
  });

  test(
    'a found agent says what it runs, and a missing one what is missing',
    () async {
      bridge.reply(
        'GET',
        '/api/external-agents',
        _json(
          _answer(
            detected: [
              _detected('codex', 'Codex', command: 'codex-acp'),
              _detected(
                'gemini',
                'Gemini CLI',
                command: 'gemini',
                installed: false,
                missing: const ['gemini', 'node'],
              ),
            ],
          ).toJson(),
        ),
      );

      await model.load();

      final found = model.items.firstWhere((row) => row.id == 'codex');
      expect(found.value, 'Found');
      expect(found.description, 'codex-acp');
      expect(found.installed, isTrue);

      final missing = model.items.firstWhere((row) => row.id == 'gemini');
      expect(missing.value, 'Not installed');
      expect(missing.description, contains('gemini'));
      expect(missing.description, contains('node'));
      expect(missing.installed, isFalse);
    },
  );

  test(
    'a project row says its name and its root, and that it is allowed',
    () async {
      bridge.reply(
        'GET',
        '/api/external-agents',
        _json(_answer(projects: const ['/home/u/alpha']).toJson()),
      );

      await model.load();

      final project = model.items.single;
      expect(project.kind, AgentRowKind.project);
      expect(project.id, '/home/u/alpha');
      expect(project.title, 'alpha');
      expect(project.description, '/home/u/alpha');
      expect(project.value, 'Allowed');
    },
  );

  test('the agents settings do not edit an account', () async {
    bridge.reply(
      'GET',
      '/api/external-agents',
      _json(
        _answer(
          agents: {
            'claude': _configured('Claude Agent'),
            'claude@sam': _configured(
              'Claude Agent (Sam)',
              accountOf: 'claude',
              person: 'sam@example.com',
            ),
          },
        ).toJson(),
      ),
    );

    await model.load();

    expect(model.items.map((row) => row.id), ['claude']);
    expect(model.items.single.title, 'Claude Agent');
  });

  test('a daemon that cannot run external agents is unavailable', () async {
    bridge.reply(
      'GET',
      '/api/external-agents',
      const FakeReply(501, body: '{"error":"unsupported method"}'),
    );

    await model.load();

    expect(model.unavailable, isTrue);
    expect(model.items, isEmpty);
    // A 501 is not a failure to read: it is this build's answer, and it is
    // not the section's error state.
    expect(model.error, isNull);
    expect(
      AgentsModel.unavailableMessage,
      "This daemon's marshal cannot run external agents yet.",
    );
  });

  test('a new agent takes its name from its label', () async {
    serveWrites();
    bridge.reply('GET', '/api/external-agents', _json(_answer().toJson()));
    await model.load();

    model.edit(AgentsModel.blank());
    model.change(
      model.editing!.copyWith(
        title: 'My Agent!',
        commandLine: 'my-agent --acp',
      ),
    );
    await model.save();

    final sent = jsonDecode(writes().single.body) as Map<String, dynamic>;
    expect((sent['agents'] as Map<String, dynamic>).keys, ['my-agent']);

    // The answer is the row the next read would give it.
    final row = model.items.single;
    expect(row.kind, AgentRowKind.configured);
    expect(row.id, 'my-agent');
    expect(row.title, 'My Agent!');
    expect(row.description, 'my-agent --acp');
    expect(row.value, 'Ready');
  });

  test('a name is cut at 32, and marshal is a name no agent takes', () async {
    serveWrites();
    bridge.reply('GET', '/api/external-agents', _json(_answer().toJson()));
    await model.load();

    model.edit(AgentsModel.blank());
    model.change(
      model.editing!.copyWith(title: 'Marshal', commandLine: 'marshal-acp'),
    );
    await model.save();
    expect(model.items.single.id, 'marshal-2');

    model.edit(AgentsModel.blank());
    model.change(
      model.editing!.copyWith(title: 'a' * 40, commandLine: 'long-acp'),
    );
    await model.save();
    expect(model.items.last.id, 'a' * 32);
  });

  test('two agents with one label get two names', () async {
    serveWrites();
    bridge.reply('GET', '/api/external-agents', _json(_answer().toJson()));
    await model.load();

    for (var i = 0; i < 2; i++) {
      model.edit(AgentsModel.blank());
      model.change(
        model.editing!.copyWith(title: 'Mine', commandLine: 'mine-acp'),
      );
      await model.save();
    }

    expect(model.items.map((row) => row.id), ['mine', 'mine-2']);
    final sent = [
      for (final request in writes())
        (jsonDecode(request.body) as Map<String, dynamic>)['agents'] as Map,
    ];
    expect(sent.map((agents) => agents.keys.single), ['mine', 'mine-2']);
  });

  test('a saved agent keeps its place', () async {
    serveWrites();
    bridge.reply(
      'GET',
      '/api/external-agents',
      _json(
        _answer(
          agents: {'alpha': _configured('Alpha'), 'beta': _configured('Beta')},
        ).toJson(),
      ),
    );
    await model.load();
    expect(model.items.map((row) => row.id), ['alpha', 'beta']);

    final alpha = model.items.first;
    model.edit(alpha);
    // A label is the row's own name to edit; the entry's name is not.
    model.change(alpha.copyWith(title: 'Zulu'));
    await model.save();

    final sent = jsonDecode(writes().single.body) as Map<String, dynamic>;
    expect((sent['agents'] as Map<String, dynamic>).keys, ['alpha']);
    expect(model.items.map((row) => row.id), ['alpha', 'beta']);
    expect(model.items.first.title, 'Zulu');
  });

  test('a quoted argument keeps its space', () async {
    final split = splitCommand('my-agent "two words" --flag');
    expect(split.$1, 'my-agent');
    expect(split.$2, ['two words', '--flag']);

    serveWrites();
    bridge.reply('GET', '/api/external-agents', _json(_answer().toJson()));
    await model.load();

    model.edit(AgentsModel.blank());
    model.change(
      model.editing!.copyWith(
        title: 'Mine',
        commandLine: 'my-agent "my dir" --acp',
      ),
    );
    await model.save();

    final sent = jsonDecode(writes().single.body) as Map<String, dynamic>;
    final entry = (sent['agents'] as Map<String, dynamic>)['mine'] as Map;
    expect(entry['command'], 'my-agent');
    expect(entry['args'], ['my dir', '--acp']);
  });

  test('nothing else is shell syntax', () {
    // A semicolon, a pipe, a variable and a glob are the words they are: the
    // command is a program and its arguments, and no shell reads it.
    final split = splitCommand('a;b|c \$HOME *.go');
    expect(split.$1, 'a;b|c');
    expect(split.$2, ['\$HOME', '*.go']);
  });

  test('an unclosed quote is refused', () async {
    expect(
      () => splitCommand('my-agent "my dir'),
      throwsA(
        isA<AgentCommandError>().having(
          (error) => error.message,
          'message',
          'Close the quote in the command.',
        ),
      ),
    );

    serveWrites();
    bridge.reply('GET', '/api/external-agents', _json(_answer().toJson()));
    await model.load();

    model.edit(AgentsModel.blank());
    model.change(
      model.editing!.copyWith(title: 'Mine', commandLine: 'my-agent "my dir'),
    );
    await model.save();

    expect(model.saveState, SaveState.failed);
    expect(model.saveError, 'Close the quote in the command.');
    // Nothing was written: there is no command to write.
    expect(writes(), isEmpty);
  });

  test('an unsaved edit can be tested', () async {
    bridge.reply(
      'POST',
      '/api/external-agents/probe',
      _json(
        const AgentProbe(
          name: 'Gemini CLI',
          version: '1.2.3',
          programPath: '/usr/bin/gemini',
          loadSession: false,
          modes: [
            AgentMode(id: 'plan', name: 'Plan'),
            AgentMode(id: 'default'),
          ],
          needsSignIn: false,
        ).toJson(),
      ),
    );
    bridge.reply('GET', '/api/external-agents', _json(_answer().toJson()));
    await model.load();

    model.edit(AgentsModel.blank());
    model.change(
      model.editing!.copyWith(title: 'Mine', commandLine: 'gemini --acp'),
    );
    await model.test();

    // The edit is sent whole, as the candidate it is: nothing was saved.
    final sent = jsonDecode(bridge.requests.last.body) as Map<String, dynamic>;
    expect(sent['name'], isNull);
    expect((sent['config'] as Map<String, dynamic>)['command'], 'gemini');
    expect(model.testing, isFalse);
    expect(model.result, isNotNull);
    expect(model.result!.name, 'Gemini CLI');
    expect(model.result!.version, '1.2.3');
    expect(model.result!.modes, [('plan', 'Plan'), ('default', 'default')]);
    expect(model.result!.error, isNull);
  });

  test('a test belongs to the edit it was made for', () async {
    serveWrites();
    bridge.reply(
      'POST',
      '/api/external-agents/probe',
      _json(
        const AgentProbe(
          name: 'Alpha',
          loadSession: false,
          modes: [AgentMode(id: 'plan')],
          needsSignIn: false,
        ).toJson(),
      ),
    );
    bridge.reply(
      'GET',
      '/api/external-agents',
      _json(_answer(agents: {'alpha': _configured('Alpha')}).toJson()),
    );
    await model.load();

    final alpha = model.items.single;
    model.edit(alpha);
    await model.test();
    expect(model.result, isNotNull);

    // A changed edit is not the edit the test was made for.
    model.change(alpha.copyWith(askMode: 'default'));
    expect(model.result, isNull);
  });

  test('a test that outlives the edit is dropped', () async {
    bridge.reply(
      'POST',
      '/api/external-agents/probe',
      FakeReply(
        200,
        headers: const {'content-type': 'application/json'},
        body: jsonEncode(
          const AgentProbe(
            name: 'Alpha',
            loadSession: false,
            modes: [AgentMode(id: 'plan')],
            needsSignIn: false,
          ).toJson(),
        ),
        delay: const Duration(milliseconds: 50),
      ),
    );
    bridge.reply(
      'GET',
      '/api/external-agents',
      _json(_answer(agents: {'alpha': _configured('Alpha')}).toJson()),
    );
    await model.load();

    final alpha = model.items.single;
    model.edit(alpha);
    final pending = model.test();
    model.change(alpha.copyWith(askMode: 'default'));
    await pending;

    expect(model.result, isNull);
  });

  test('a failed test is the agent\'s own words', () async {
    bridge.reply(
      'POST',
      '/api/external-agents/probe',
      _json(
        const AgentProbe(
          loadSession: false,
          modes: [],
          needsSignIn: false,
          error: 'gemini exited with status 1',
        ).toJson(),
      ),
    );
    bridge.reply(
      'GET',
      '/api/external-agents',
      _json(_answer(agents: {'alpha': _configured('Alpha')}).toJson()),
    );
    await model.load();

    model.edit(model.items.single);
    await model.test();

    expect(model.result!.error, 'gemini exited with status 1');
  });

  test('a secret is sent and not kept', () async {
    serveWrites();
    bridge.reply(
      'GET',
      '/api/external-agents',
      _json(
        _answer(
          agents: {
            'alpha': _configured('Alpha', keys: const ['GEMINI_API_KEY']),
          },
        ).toJson(),
      ),
    );
    await model.load();

    final alpha = model.items.single;
    model.edit(alpha);
    await model.setSecret(alpha, 'GEMINI_API_KEY', 'sk-live-value');

    final sent = writes().single;
    expect(sent.method, 'PUT');
    expect(sent.uri, '/api/external-agents/alpha/secrets/GEMINI_API_KEY');
    expect(jsonDecode(sent.body), {'value': 'sk-live-value'});

    // The name is all the row reports afterwards: the value is nowhere.
    expect(model.items.single.secrets, ['GEMINI_API_KEY']);
    expect(model.editing!.secrets, ['GEMINI_API_KEY']);
    expect(_words(model.items.single), isNot(contains('sk-live-value')));
    expect(_words(model.editing!), isNot(contains('sk-live-value')));
  });

  test('a secret is removed by its name', () async {
    serveWrites();
    bridge.reply(
      'GET',
      '/api/external-agents',
      _json(
        _answer(
          agents: {
            'alpha': _configured(
              'Alpha',
              keys: const ['GEMINI_API_KEY'],
              secrets: const ['GEMINI_API_KEY'],
            ),
          },
        ).toJson(),
      ),
    );
    await model.load();

    final alpha = model.items.single;
    expect(alpha.secrets, ['GEMINI_API_KEY']);
    await model.removeSecret(alpha, 'GEMINI_API_KEY');

    expect(writes().single.method, 'DELETE');
    expect(model.items.single.secrets, isEmpty);
    expect(model.items.single.keys, ['GEMINI_API_KEY']);
  });

  test('an agent being added offers no secret yet', () async {
    serveWrites();
    bridge.reply(
      'GET',
      '/api/external-agents',
      _json(
        _answer(
          detected: [
            _detected('gemini', 'Gemini CLI', keys: const ['GEMINI_API_KEY']),
          ],
        ).toJson(),
      ),
    );
    await model.load();

    final detected = model.items.single;
    final adding = model.adding(detected);
    expect(adding.keys, ['GEMINI_API_KEY']);
    // Nothing is stored under a name the daemon does not hold yet.
    expect(adding.secrets, isEmpty);

    model.edit(adding);
    await model.setSecret(adding, 'GEMINI_API_KEY', 'sk-live-value');

    expect(writes(), isEmpty);
    expect(model.editing!.secrets, isEmpty);
  });

  test('removing an agent sends a null, and takes its row', () async {
    serveWrites();
    bridge.reply(
      'GET',
      '/api/external-agents',
      _json(_answer(agents: {'alpha': _configured('Alpha')}).toJson()),
    );
    await model.load();

    await model.remove(model.items.single);

    final sent = jsonDecode(writes().single.body) as Map<String, dynamic>;
    expect(sent['agents'], {'alpha': null});
    expect(model.items, isEmpty);
  });

  test(
    'revoking a project sends a false permission, and takes its row',
    () async {
      serveWrites();
      bridge.reply(
        'GET',
        '/api/external-agents',
        _json(_answer(projects: const ['/home/u/alpha']).toJson()),
      );
      await model.load();

      await model.revoke(model.items.single);

      final sent = writes().single;
      expect(sent.uri, '/api/external-agents/projects');
      expect(jsonDecode(sent.body), {
        'root': '/home/u/alpha',
        'allowed': false,
      });
      expect(model.items, isEmpty);
    },
  );

  test('the key store is where the bridge says a value is kept', () async {
    bridge.reply(
      'GET',
      '/api/external-agents',
      _json(_answer(keyStore: 'file').toJson()),
    );

    await model.load();

    expect(model.keyStore, 'file');
  });
}
