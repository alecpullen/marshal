import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/agent_registry_model.dart';
import 'package:marshal_app/src/model/agents_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/settings/agents_section.dart';
import 'package:marshal_app/src/ui/settings/settings_place.dart';

/// A transport that answers canned routes and records what was asked.
class _Scripted implements Transport {
  _Scripted(this._replies);

  final Map<String, Response> _replies;
  final requests = <Request>[];

  @override
  Future<Response> send(Request request) async {
    requests.add(request);
    return _replies['${request.method} ${request.path}'] ??
        Response(status: 404, body: jsonEncode({'error': 'no canned route'}));
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}

/// GET /api/external-agents' body: every part a test does not name is empty.
Map<String, dynamic> _answer({
  Map<String, dynamic> agents = const {},
  List<Map<String, dynamic>> detected = const [],
  List<String> projects = const [],
  String keyStore = 'keychain',
}) => {
  'agents': agents,
  'detected': detected,
  'projects': projects,
  'keyStore': keyStore,
};

/// One entry Marshal holds.
Map<String, dynamic> _agent(
  String title, {
  String command = 'agent-acp',
  List<String> args = const [],
  List<String> envPass = const [],
  List<String> envNames = const [],
  List<String> secrets = const [],
  List<String> keys = const [],
  String askMode = 'plan',
  String actMode = 'default',
  String signIn = 'agent',
  bool ownSignIn = false,
  bool personal = false,
  bool ownerOnly = false,
  String person = '',
  String problem = '',
  String version = '',
  bool changed = false,
  bool plans = false,
}) => {
  'title': title,
  'plans': plans,
  'command': command,
  if (args.isNotEmpty) 'args': args,
  if (envPass.isNotEmpty) 'envPass': envPass,
  if (envNames.isNotEmpty) 'envNames': envNames,
  if (secrets.isNotEmpty) 'secrets': secrets,
  if (keys.isNotEmpty) 'keys': keys,
  if (problem.isNotEmpty) 'problem': problem,
  if (ownSignIn) 'ownSignIn': true,
  if (personal) 'personal': true,
  if (ownerOnly) 'ownerOnly': true,
  if (person.isNotEmpty) 'person': person,
  if (signIn.isNotEmpty) 'signIn': signIn,
  if (version.isNotEmpty) 'version': version,
  if (changed) 'changed': true,
  'askMode': askMode,
  'actMode': actMode,
};

/// One agent this machine was found to have.
Map<String, dynamic> _detected(
  String id,
  String title, {
  String command = 'agent-acp',
  bool installed = true,
  List<String> missing = const [],
  String signIn = 'agent',
  String docs = 'https://example.com/agent',
}) => {
  'id': id,
  'title': title,
  'command': command,
  'installed': installed,
  if (missing.isNotEmpty) 'missing': missing,
  if (signIn.isNotEmpty) 'signIn': signIn,
  if (docs.isNotEmpty) 'docs': docs,
};

/// GET /api/external-agents/registry's body: one agent Marshal installed,
/// whose version before this one is kept.
Map<String, dynamic> _registry({
  String id = 'goose',
  String agent = 'goose',
  String installed = '1.2.0',
  String previous = '1.1.0',
}) => {
  'source': registryURL,
  'fetchedAt': 1700000000000,
  'platform': 'linux-x86_64',
  'agents': [
    {
      'id': id,
      'name': 'Goose',
      'version': '1.2.0',
      'state': 'installed',
      'installed': installed,
      'previous': previous,
      'agent': agent,
    },
  ],
};

/// POST /api/external-agents/probe's answer: a test that worked.
Map<String, dynamic> _probe({
  String name = 'Agent',
  String version = '1.2.3',
  String programPath = '/usr/local/bin/agent-acp',
  List<Map<String, dynamic>> modes = const [
    {'id': 'plan', 'name': 'Plan'},
    {'id': 'acceptEdits', 'name': 'Accept edits'},
  ],
  bool needsSignIn = false,
  List<String> missingEnv = const [],
  String? error,
}) => {
  'name': name,
  'version': version,
  'programPath': programPath,
  'loadSession': true,
  'modes': modes,
  'needsSignIn': needsSignIn,
  if (missingEnv.isNotEmpty) 'missingEnv': missingEnv,
  'error': ?error,
};

/// Settings' Agents section (external-agents plan 2, task 10): the agents
/// Marshal holds, the ones a machine was found to have, and the projects
/// allowed to start one.
void main() {
  /// The section's list and the place's names are one list, in one order: an
  /// address names its section by that name (model/place.dart).
  test('the section names and kinds are one list', () {
    final kinds = SettingsSectionKind.values;
    expect(kinds, hasLength(settingsSections.length));
    for (var index = 0; index < kinds.length; index++) {
      expect(kinds[index].name, settingsSections[index], reason: '$index');
    }
  });

  Future<void> pump(WidgetTester tester, Widget screen) async {
    tester.view.physicalSize = const Size(1200, 1200);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: screen),
    );
  }

  /// A model over [transport], read once.
  Future<AgentsModel> read(Transport transport) async {
    final model = AgentsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();
    return model;
  }

  /// The input inside the field labelled [label].
  Finder inputOf(String label) => find.descendant(
    of: find.ancestor(of: find.text(label), matching: find.byType(Field)),
    matching: find.byType(EditableText),
  );

  /// One of the key rows' names, which a field's hint may also spell.
  Finder keyRow(String name) =>
      find.descendant(of: find.byType(Rows), matching: find.text(name));

  /// Scrolls to [finder] and taps it, as a person reading the sheet would.
  Future<void> tapAt(WidgetTester tester, Finder finder) async {
    await tester.ensureVisible(finder);
    await tester.pumpAndSettle();
    await tester.tap(finder);
    await tester.pumpAndSettle();
  }

  testWidgets('a found agent is added in two presses', (tester) async {
    final transport = _Scripted({
      'GET /api/external-agents': Response(
        status: 200,
        body: jsonEncode(
          _answer(
            detected: [_detected('codex', 'Codex', command: 'codex-acp')],
          ),
        ),
      ),
      'PUT /api/external-agents': const Response(status: 200, body: ''),
    });
    final model = await read(transport);
    await pump(tester, AgentsSection(model: model));

    // The row, then Add: nothing else is typed.
    await tapAt(tester, find.text('Codex'));
    await tapAt(tester, find.text('Add'));

    final puts = [
      for (final request in transport.requests)
        if (request.method == 'PUT' && request.path == '/api/external-agents')
          request,
    ];
    expect(puts, hasLength(1));
    final written = (puts.single.body! as dynamic).agents as Map;
    expect(written.keys, ['codex']);
    expect(written['codex'].command, 'codex-acp');
    // The row it left behind is the agent Marshal now holds.
    expect(
      model.items.where((row) => row.kind == AgentRowKind.configured),
      hasLength(1),
    );
  });

  testWidgets('a custom agent is added', (tester) async {
    final transport = _Scripted({
      'GET /api/external-agents': Response(
        status: 200,
        body: jsonEncode(_answer()),
      ),
      'PUT /api/external-agents': const Response(status: 200, body: ''),
    });
    final model = await read(transport);
    await pump(tester, AgentsSection(model: model));

    await tapAt(tester, find.text('Custom agent'));
    await tester.enterText(inputOf('Label'), 'My agent');
    await tester.pumpAndSettle();
    await tester.enterText(inputOf('Command'), 'my-agent-acp --flag');
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save'));
    await tester.pumpAndSettle();

    final puts = [
      for (final request in transport.requests)
        if (request.method == 'PUT' && request.path == '/api/external-agents')
          request,
    ];
    expect(puts, hasLength(1));
    final written = (puts.single.body! as dynamic).agents as Map;
    expect(written.keys, ['my-agent']);
    expect(written['my-agent'].command, 'my-agent-acp');
    expect(written['my-agent'].args, ['--flag']);
  });

  testWidgets('a problem is shown on its row', (tester) async {
    const problem = 'The agent exited before it answered.';
    final transport = _Scripted({
      'GET /api/external-agents': Response(
        status: 200,
        body: jsonEncode(
          _answer(agents: {'alpha': _agent('Agent Alpha', problem: problem)}),
        ),
      ),
    });
    final model = await read(transport);
    await pump(tester, AgentsSection(model: model));

    // In the row itself, not only after it is opened.
    expect(find.text(problem), findsOneWidget);
    expect(find.text('Needs attention'), findsOneWidget);
  });

  testWidgets('a test\'s modes fill the menus', (tester) async {
    final transport = _Scripted({
      'GET /api/external-agents': Response(
        status: 200,
        body: jsonEncode(
          _answer(agents: {'alpha': _agent('Agent Alpha', askMode: 'plan')}),
        ),
      ),
      'POST /api/external-agents/probe': Response(
        status: 200,
        body: jsonEncode(_probe()),
      ),
    });
    final model = await read(transport);
    await pump(tester, AgentsSection(model: model));

    await tapAt(tester, find.text('Agent Alpha'));
    // Before the test each stored mode is a pill, and nothing lists the others.
    expect(find.byType(Pill), findsNWidgets(2));
    expect(find.byType(Menu), findsNothing);
    expect(find.text('Plan'), findsNothing);

    await tapAt(tester, find.text('Test'));

    // The test's own names now stand where the stored ids did, and the one it
    // did not list says so.
    expect(find.text('Plan'), findsOneWidget);
    expect(
      find.text('default is not offered by this version.'),
      findsOneWidget,
    );

    // And the menu offers every mode the test found.
    await tapAt(tester, find.text('Plan'));
    expect(find.text('Accept edits'), findsOneWidget);
  });

  testWidgets('sign-in names the program and the host', (tester) async {
    final transport = _Scripted({
      'GET /api/external-agents': Response(
        status: 200,
        body: jsonEncode(
          _answer(agents: {'claude': _agent('Claude Agent', signIn: 'claude')}),
        ),
      ),
      'POST /api/external-agents/probe': Response(
        status: 200,
        body: jsonEncode(
          _probe(needsSignIn: true, error: 'Run claude and sign in first.'),
        ),
      ),
    });
    final model = await read(transport);
    await pump(tester, AgentsSection(model: model, machine: 'studio'));

    await tapAt(tester, find.text('Claude Agent'));
    await tapAt(tester, find.text('Test'));

    expect(
      find.text('Run claude in a terminal on studio, then test again.'),
      findsOneWidget,
    );
    expect(find.text('Run claude and sign in first.'), findsOneWidget);
  });

  testWidgets('no field shows a variable\'s value', (tester) async {
    const value = 'sk-live-never-shown';
    final transport = _Scripted({
      'GET /api/external-agents': Response(
        status: 200,
        body: jsonEncode(
          _answer(
            agents: {
              'gemini': _agent('Gemini CLI', keys: ['GEMINI_API_KEY']),
            },
          ),
        ),
      ),
      'PUT /api/external-agents/gemini/secrets/GEMINI_API_KEY': const Response(
        status: 200,
        body: '',
      ),
    });
    final model = await read(transport);
    await pump(tester, AgentsSection(model: model));

    await tapAt(tester, find.text('Gemini CLI'));
    await tapAt(tester, keyRow('GEMINI_API_KEY'));
    await tester.enterText(inputOf('New value for GEMINI_API_KEY'), value);
    await tester.pumpAndSettle();
    await tapAt(tester, find.text('Save key'));

    final puts = [
      for (final request in transport.requests)
        if (request.path.contains('/secrets/')) request,
    ];
    expect(puts, hasLength(1));
    expect((puts.single.body! as dynamic).value, value);
    // Nothing on screen, and nothing the model holds, is the value again.
    expect(find.text(value), findsNothing);
    expect(find.textContaining(value), findsNothing);
    for (final row in model.items) {
      expect(row.description.contains(value), isFalse);
      expect(row.envPass.contains(value), isFalse);
    }
  });

  testWidgets('a key is set, and the field is empty afterwards', (
    tester,
  ) async {
    const value = 'AIza-never-shown';
    final transport = _Scripted({
      'GET /api/external-agents': Response(
        status: 200,
        body: jsonEncode(
          _answer(
            agents: {
              'gemini': _agent('Gemini CLI', keys: ['GEMINI_API_KEY']),
            },
          ),
        ),
      ),
      'PUT /api/external-agents/gemini/secrets/GEMINI_API_KEY': const Response(
        status: 200,
        body: '',
      ),
    });
    final model = await read(transport);
    await pump(tester, AgentsSection(model: model));

    await tapAt(tester, find.text('Gemini CLI'));
    await tapAt(tester, keyRow('GEMINI_API_KEY'));
    await tester.enterText(inputOf('New value for GEMINI_API_KEY'), value);
    await tester.pumpAndSettle();
    await tapAt(tester, find.text('Save key'));

    // The row now says it is set, and the field it opened is empty.
    expect(find.text('Set'), findsOneWidget);
    await tapAt(tester, keyRow('GEMINI_API_KEY'));
    expect(
      tester
          .widget<EditableText>(inputOf('New value for GEMINI_API_KEY'))
          .controller
          .text,
      isEmpty,
    );
  });

  testWidgets('Claude offers no key', (tester) async {
    final transport = _Scripted({
      'GET /api/external-agents': Response(
        status: 200,
        body: jsonEncode(
          _answer(
            agents: {
              'claude': _agent(
                'Claude Agent',
                signIn: 'claude',
                ownSignIn: true,
              ),
            },
          ),
        ),
      ),
    });
    final model = await read(transport);
    await pump(tester, AgentsSection(model: model));

    await tapAt(tester, find.text('Claude Agent'));

    expect(
      find.text(
        'Claude Agent signs in with claude itself. Marshal keeps nothing for '
        'it.',
      ),
      findsOneWidget,
    );
    expect(find.text('Another variable'), findsNothing);
  });

  testWidgets('removing asks first', (tester) async {
    final transport = _Scripted({
      'GET /api/external-agents': Response(
        status: 200,
        body: jsonEncode(_answer(agents: {'alpha': _agent('Agent Alpha')})),
      ),
      'PUT /api/external-agents': const Response(status: 200, body: ''),
    });
    final model = await read(transport);
    await pump(tester, AgentsSection(model: model));

    await tapAt(tester, find.text('Agent Alpha'));
    await tapAt(tester, find.text('Remove'));

    // Nothing is written until the loss is confirmed.
    expect(
      find.text(
        'Agents that ran on it can still be read. They cannot run another turn.',
      ),
      findsOneWidget,
    );
    expect(
      transport.requests.where((request) => request.method == 'PUT'),
      isEmpty,
    );

    await tapAt(tester, find.text('Remove the agent'));
    final puts = [
      for (final request in transport.requests)
        if (request.method == 'PUT') request,
    ];
    expect(puts, hasLength(1));
    expect((puts.single.body! as dynamic).agents, {'alpha': null});
    expect(model.items, isEmpty);
  });

  testWidgets('a project\'s permission is taken back', (tester) async {
    final transport = _Scripted({
      'GET /api/external-agents': Response(
        status: 200,
        body: jsonEncode(_answer(projects: ['/home/u/marshal'])),
      ),
      'PUT /api/external-agents/projects': const Response(
        status: 200,
        body: '',
      ),
    });
    final model = await read(transport);
    await pump(tester, AgentsSection(model: model));

    await tapAt(tester, find.text('marshal'));
    // What the permission does, in the design's words, before it is taken
    // back.
    expect(
      find.textContaining('The permission is one per project root'),
      findsOneWidget,
    );
    await tapAt(tester, find.text('Stop allowing'));
    await tapAt(tester, find.text('Stop allowing'));

    final puts = [
      for (final request in transport.requests)
        if (request.method == 'PUT' &&
            request.path == '/api/external-agents/projects')
          request,
    ];
    expect(puts, hasLength(1));
    expect((puts.single.body! as dynamic).root, '/home/u/marshal');
    expect((puts.single.body! as dynamic).allowed, isFalse);
    expect(model.items, isEmpty);
  });

  testWidgets('an old daemon is unavailable', (tester) async {
    final transport = _Scripted({
      'GET /api/external-agents': Response(
        status: 501,
        body: jsonEncode({'error': 'no route'}),
      ),
    });
    final model = await read(transport);
    await pump(tester, AgentsSection(model: model));

    // Nothing here can work, and a retry cannot change that: the section says
    // so, and offers no way to add an agent that could never run.
    expect(model.unavailable, isTrue);
    expect(find.text(AgentsModel.unavailableMessage), findsOneWidget);
    expect(find.text('Custom agent'), findsNothing);
  });

  testWidgets('the header names another host', (tester) async {
    final transport = _Scripted({
      'GET /api/external-agents': Response(
        status: 200,
        body: jsonEncode(_answer()),
      ),
    });
    final model = await read(transport);

    await pump(tester, AgentsSection(model: model));
    expect(
      find.textContaining('running the agent’s own command on this machine'),
      findsOneWidget,
    );

    await pump(tester, AgentsSection(model: model, machine: 'studio'));
    expect(
      find.textContaining('running the agent’s own command on studio'),
      findsOneWidget,
    );
  });

  testWidgets('an installed agent\'s row says its version', (tester) async {
    final transport = _Scripted({
      'GET /api/external-agents': Response(
        status: 200,
        body: jsonEncode(
          _answer(agents: {'goose': _agent('Goose', version: '1.2.0')}),
        ),
      ),
    });
    final model = await read(transport);
    await pump(tester, AgentsSection(model: model));

    // Which version Marshal put there, where a hand-written entry says Ready.
    expect(find.text('Installed 1.2.0'), findsOneWidget);
    expect(find.text('Ready'), findsNothing);
  });

  testWidgets('going back asks first', (tester) async {
    final transport = _Scripted({
      'GET /api/external-agents': Response(
        status: 200,
        body: jsonEncode(
          _answer(agents: {'goose': _agent('Goose', version: '1.2.0')}),
        ),
      ),
      // The registry's read rows are the only thing that knows the version
      // before this one, and nothing here fetches for it.
      'GET /api/external-agents/registry': Response(
        status: 200,
        body: jsonEncode(_registry()),
      ),
      'POST /api/external-agents/registry/rollback': const Response(
        status: 200,
        body: '',
      ),
    });
    final model = await read(transport);
    final registry = AgentRegistryModel(BridgeClient(transport), agents: model);
    addTearDown(registry.dispose);
    await registry.open();
    await pump(tester, AgentsSection(model: model, registry: registry));

    await tapAt(tester, find.text('Goose'));
    await tapAt(tester, find.text('Go back to 1.1.0'));

    // Nothing is sent until the loss is confirmed.
    expect(find.text('Go back to 1.1.0?'), findsOneWidget);
    expect(
      transport.requests.where(
        (request) => request.path.endsWith('/registry/rollback'),
      ),
      isEmpty,
    );

    await tapAt(tester, find.text('Go back'));

    final sent = [
      for (final request in transport.requests)
        if (request.path.endsWith('/registry/rollback')) request,
    ];
    expect(sent, hasLength(1));
    expect((sent.single.body! as dynamic).agent, 'goose');
    // The section reads its rows again, so the version in use is the one the
    // daemon now holds.
    expect(registry.rollingBack, isFalse);
    expect(registry.rollbackError, isEmpty);
    expect(
      transport.requests.where(
        (request) =>
            request.method == 'GET' && request.path == '/api/external-agents',
      ),
      hasLength(greaterThan(1)),
    );
  });

  testWidgets('a changed program is said', (tester) async {
    final transport = _Scripted({
      'GET /api/external-agents': Response(
        status: 200,
        body: jsonEncode(
          _answer(
            agents: {'goose': _agent('Goose', version: '1.2.0', changed: true)},
          ),
        ),
      ),
    });
    final model = await read(transport);
    await pump(tester, AgentsSection(model: model));

    await tapAt(tester, find.text('Goose'));

    expect(
      find.text(
        'This program has changed since Marshal installed it. Some agents '
        'update themselves; reinstall it if you did not expect that.',
      ),
      findsOneWidget,
    );
  });

  testWidgets('removing an installed agent says its files are deleted', (
    tester,
  ) async {
    final transport = _Scripted({
      'GET /api/external-agents': Response(
        status: 200,
        body: jsonEncode(
          _answer(agents: {'goose': _agent('Goose', version: '1.2.0')}),
        ),
      ),
      'PUT /api/external-agents': const Response(status: 200, body: ''),
    });
    final model = await read(transport);
    await pump(tester, AgentsSection(model: model));

    await tapAt(tester, find.text('Goose'));
    await tapAt(tester, find.text('Remove'));

    // The files Marshal unpacked are the loss, not only the entry.
    expect(
      find.text(
        'Its files are deleted. Agents that ran on it can still be read. They '
        'cannot run another turn.',
      ),
      findsOneWidget,
    );
  });

  testWidgets('a personal agent states its terms and its own folder', (
    tester,
  ) async {
    final transport = _Scripted({
      'GET /api/external-agents': Response(
        status: 200,
        body: jsonEncode(
          _answer(
            agents: {
              'antigravity': _agent(
                'Antigravity',
                command: 'agy',
                args: ['acp'],
                signIn: 'agy acp --login',
                ownSignIn: true,
                personal: true,
                ownerOnly: true,
                person: 'sam@example.com',
              ),
            },
          ),
        ),
      ),
    });
    final model = await read(transport);
    await pump(tester, AgentsSection(model: model));
    await tapAt(tester, find.text('Antigravity'));

    expect(
      find.text(
        "Google's terms do not let people share one account, so only its "
        'owner can use it.',
      ),
      findsOneWidget,
    );
    expect(find.text('Only sam@example.com can use it.'), findsOneWidget);
    expect(
      find.text(
        'It runs from a folder of its own, with none of your own '
        'Antigravity rules. Sign in once with:',
      ),
      findsOneWidget,
    );
    expect(find.text('marshal agents login antigravity'), findsOneWidget);
  });

  testWidgets('Claude Agent does not carry Antigravity\'s sentences', (
    tester,
  ) async {
    final transport = _Scripted({
      'GET /api/external-agents': Response(
        status: 200,
        body: jsonEncode(
          _answer(
            agents: {
              'claude': _agent(
                'Claude Agent',
                command: 'claude-agent-acp',
                signIn: 'claude',
                ownSignIn: true,
              ),
            },
          ),
        ),
      ),
    });
    final model = await read(transport);
    await pump(tester, AgentsSection(model: model));
    await tapAt(tester, find.text('Claude Agent'));

    expect(find.textContaining('Google\'s terms'), findsNothing);
    expect(
      find.textContaining('marshal agents login antigravity'),
      findsNothing,
    );
    expect(
      find.textContaining('none of your own Antigravity rules'),
      findsNothing,
    );
  });

  testWidgets('an allowed project names Antigravity\'s own servers', (
    tester,
  ) async {
    final transport = _Scripted({
      'GET /api/external-agents': Response(
        status: 200,
        body: jsonEncode(
          _answer(
            agents: {
              'antigravity': _agent(
                'Antigravity',
                command: 'agy',
                args: ['acp'],
                personal: true,
                ownSignIn: true,
              ),
            },
            projects: ['/home/u/marshal'],
          ),
        ),
      ),
    });
    final model = await read(transport);
    await pump(tester, AgentsSection(model: model));
    await tapAt(tester, find.text('marshal'));

    expect(
      find.text(
        'Antigravity also starts the servers this project lists in '
        '.agents/mcp_config.json.',
      ),
      findsOneWidget,
    );
  });

  testWidgets('an allowed project with no Antigravity entry says nothing', (
    tester,
  ) async {
    final transport = _Scripted({
      'GET /api/external-agents': Response(
        status: 200,
        body: jsonEncode(
          _answer(
            detected: [
              _detected(
                'antigravity',
                'Antigravity',
                command: 'agy',
                installed: false,
                missing: ['agy'],
              ),
            ],
            projects: ['/home/u/marshal'],
          ),
        ),
      ),
    });
    final model = await read(transport);
    await pump(tester, AgentsSection(model: model));
    await tapAt(tester, find.text('marshal'));

    expect(
      find.textContaining('Antigravity also starts the servers'),
      findsNothing,
    );
  });
}
