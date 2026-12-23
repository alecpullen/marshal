import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/agent_registry_model.dart';
import 'package:marshal_app/src/model/agents_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/settings/agent_registry_sheet.dart';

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

/// One registry entry as the bridge lists it: the parts a test does not name
/// are the ones a machine with nothing installed gives.
Map<String, dynamic> _agent(
  String id,
  String name, {
  String version = '1.3.0',
  String state = 'installable',
  String description = 'An agent that speaks the protocol',
  List<String> authors = const [],
  String repository = '',
  String license = '',
  String licenseURL = '',
  String archive = _archive,
  String sha256 = _sum,
  String command = '',
  String installed = '',
  String previous = '',
  String agent = '',
}) => {
  'id': id,
  'name': name,
  'version': version,
  'state': state,
  if (description.isNotEmpty) 'description': description,
  if (authors.isNotEmpty) 'authors': authors,
  if (repository.isNotEmpty) 'repository': repository,
  if (license.isNotEmpty) 'license': license,
  if (licenseURL.isNotEmpty) 'licenseUrl': licenseURL,
  if (archive.isNotEmpty) 'archive': archive,
  if (sha256.isNotEmpty) 'sha256': sha256,
  if (command.isNotEmpty) 'command': command,
  if (installed.isNotEmpty) 'installed': installed,
  if (previous.isNotEmpty) 'previous': previous,
  if (agent.isNotEmpty) 'agent': agent,
};

const String _archive =
    'https://cdn.agentclientprotocol.com/agents/goose/1.3.0/'
    'goose-x86_64-unknown-linux-gnu.tar.gz';

const String _sum =
    '0123456789abcdef0123456789abcdef0123456789abcdef'
    '0123456789abcdef';

/// GET /api/external-agents/registry's body.
Map<String, dynamic> _registry(
  List<Map<String, dynamic>> agents, {
  int? fetchedAt = 1700000000000,
  String platform = 'linux-x86_64',
  Map<String, dynamic>? install,
}) => {
  'source':
      'https://cdn.agentclientprotocol.com/registry/v1/latest/registry.json',
  'fetchedAt': ?fetchedAt,
  'platform': platform,
  'agents': agents,
  'install': ?install,
};

/// One install as the bridge reports it.
Map<String, dynamic> _installProgress(
  String state, {
  String id = 'gemini',
  String version = '2026.11.0',
  int received = 4404019,
  int? total = 12582912,
  String? agent,
  String? error,
}) => {
  'id': id,
  'version': version,
  'state': state,
  'received': received,
  'total': ?total,
  'agent': ?agent,
  'error': ?error,
};

void main() {
  Future<void> pump(WidgetTester tester, Widget screen) async {
    tester.view.physicalSize = const Size(1200, 1400);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: screen),
    );
  }

  /// A model over [transport], opened so the cache has been read.
  Future<AgentRegistryModel> open(
    Transport transport, {
    AgentsModel? agents,
    Duration poll = const Duration(milliseconds: 50),
  }) async {
    final model = AgentRegistryModel(
      BridgeClient(transport),
      agents: agents,
      pollInterval: poll,
    );
    addTearDown(model.dispose);
    await model.open();
    return model;
  }

  Widget sheet(AgentRegistryModel model, {String host = 'studio'}) =>
      agentRegistrySheet(model: model, host: host, now: () => shellNow);

  /// The requests sent to one route, by method.
  List<Request> to(Transport transport, String method, String path) => [
    for (final request in (transport as _Scripted).requests)
      if (request.method == method && request.path == path) request,
  ];

  /// A name inside the list, which the search field may also spell.
  Finder row(String name) =>
      find.descendant(of: find.byType(Rows), matching: find.text(name));

  Future<void> tapAt(WidgetTester tester, Finder finder) async {
    await tester.ensureVisible(finder);
    await tester.pumpAndSettle();
    await tester.tap(finder);
    await tester.pumpAndSettle();
  }

  /// Whether the one press labelled [label] can be tapped.
  bool enabled(WidgetTester tester, String label) =>
      tester
          .widget<Btn>(
            find.ancestor(of: find.text(label), matching: find.byType(Btn)),
          )
          .onTap !=
      null;

  testWidgets('the sheet fetches only when asked', (tester) async {
    final transport = _Scripted({
      'GET /api/external-agents/registry': Response(
        status: 200,
        body: jsonEncode(_registry(const [], fetchedAt: null)),
      ),
      'POST /api/external-agents/registry/fetch': Response(
        status: 200,
        body: jsonEncode(
          _registry([_agent('goose', 'goose', state: 'installable')]),
        ),
      ),
    });
    final model = await open(transport);

    // Reading what this machine has is not fetching: one request, and it is
    // the cached list (plan 3: nothing is fetched until a person asks).
    expect(to(transport, 'GET', '/api/external-agents/registry'), hasLength(1));
    expect(
      to(transport, 'POST', '/api/external-agents/registry/fetch'),
      isEmpty,
    );

    await pump(tester, sheet(model));
    // Before a first fetch the sheet says what the registry is, and offers it.
    expect(
      find.textContaining('The ACP registry lists agents that speak'),
      findsOneWidget,
    );
    expect(find.text(registryURL), findsOneWidget);
    expect(
      to(transport, 'POST', '/api/external-agents/registry/fetch'),
      isEmpty,
    );

    await tapAt(tester, find.text('Show the registry'));
    expect(
      to(transport, 'POST', '/api/external-agents/registry/fetch'),
      hasLength(1),
    );
    expect(row('goose'), findsOneWidget);
  });

  testWidgets('the confirmation names the host, the publisher and the '
      'checksum', (tester) async {
    final transport = _Scripted({
      'GET /api/external-agents/registry': Response(
        status: 200,
        body: jsonEncode(
          _registry([
            _agent(
              'gemini',
              'Gemini CLI',
              version: '2026.11.0',
              authors: ['Google'],
              repository: 'https://github.com/google-gemini/gemini-cli',
              license: 'Apache-2.0',
              licenseURL: 'https://www.apache.org/licenses/LICENSE-2.0',
            ),
          ]),
        ),
      ),
    });
    final model = await open(transport);
    await pump(tester, sheet(model));

    await tapAt(tester, find.text('Gemini CLI'));

    // Who publishes it, what the download is, and which file it must be.
    expect(find.text('Google'), findsOneWidget);
    expect(find.text('Apache-2.0'), findsOneWidget);
    expect(
      find.text('https://www.apache.org/licenses/LICENSE-2.0'),
      findsOneWidget,
    );
    expect(find.text('cdn.agentclientprotocol.com'), findsOneWidget);
    expect(find.text(_archive), findsOneWidget);
    expect(find.text(_sum), findsOneWidget);
    // The one press is the confirmation, and it names what will happen.
    expect(find.text('Install Gemini CLI 2026.11.0'), findsOneWidget);
    expect(
      find.textContaining('It will run on studio as you.'),
      findsOneWidget,
    );
  });

  testWidgets('an agent is installed and its row opens', (tester) async {
    final transport = _Scripted({
      'GET /api/external-agents/registry': Response(
        status: 200,
        body: jsonEncode(
          _registry([_agent('gemini', 'Gemini CLI', version: '2026.11.0')]),
        ),
      ),
      'POST /api/external-agents/registry/install': Response(
        status: 200,
        body: jsonEncode(_installProgress('downloading')),
      ),
      'GET /api/external-agents/registry/install': Response(
        status: 200,
        body: jsonEncode(
          _installProgress('done', received: 12582912, agent: 'gemini'),
        ),
      ),
      'GET /api/external-agents': Response(
        status: 200,
        body: jsonEncode({
          'agents': {
            'gemini': {
              'title': 'Gemini CLI',
              'plans': false,
              'command': 'gemini',
              'args': ['--acp'],
              'askMode': 'default',
              'actMode': 'default',
              'signIn': 'gemini',
            },
          },
          'detected': const [],
          'projects': const [],
          'keyStore': 'keychain',
        }),
      ),
    });
    final agents = AgentsModel(BridgeClient(transport));
    addTearDown(agents.dispose);
    final model = await open(transport, agents: agents);

    await pump(tester, sheet(model));
    await tapAt(tester, find.text('Gemini CLI'));
    await tapAt(tester, find.text('Install Gemini CLI 2026.11.0'));

    // Exactly the row that was shown: its id, its version, its download and
    // the checksum the registry listed for it.
    final installs = to(
      transport,
      'POST',
      '/api/external-agents/registry/install',
    );
    expect(installs, hasLength(1));
    final sent = installs.single.body! as dynamic;
    expect(sent.id, 'gemini');
    expect(sent.version, '2026.11.0');
    expect(sent.archive, _archive);
    expect(sent.sha256, _sum);

    // It ends, and the agent it made is the one in front of the person.
    await tester.pump(const Duration(milliseconds: 200));
    await tester.pumpAndSettle();
    expect(agents.editing?.id, 'gemini');
  });

  testWidgets('progress is drawn and cancelled', (tester) async {
    final transport = _Scripted({
      'GET /api/external-agents/registry': Response(
        status: 200,
        body: jsonEncode(
          _registry([_agent('gemini', 'Gemini CLI', version: '2026.11.0')]),
        ),
      ),
      'POST /api/external-agents/registry/install': Response(
        status: 200,
        body: jsonEncode(_installProgress('downloading')),
      ),
      'GET /api/external-agents/registry/install': Response(
        status: 200,
        body: jsonEncode(_installProgress('downloading', received: 5242880)),
      ),
      'DELETE /api/external-agents/registry/install': const Response(
        status: 200,
        body: '',
      ),
    });
    final model = await open(transport);

    await pump(tester, sheet(model));
    await tapAt(tester, find.text('Gemini CLI'));
    await tapAt(tester, find.text('Install Gemini CLI 2026.11.0'));

    // A bar with how much has arrived, the state in words, and Cancel.
    expect(find.byType(Meter), findsOneWidget);
    expect(find.text('Downloading'), findsWidgets);
    expect(find.text('Cancel'), findsOneWidget);
    // Nothing else can be installed while one is: its press says why.
    await tapAt(tester, find.text('Back to the list'));
    expect(find.text('Downloading'), findsWidgets);

    await tapAt(tester, find.text('Cancel'));
    expect(
      to(transport, 'DELETE', '/api/external-agents/registry/install'),
      hasLength(1),
    );
  });

  testWidgets('a failed install leaves every other row installable', (
    tester,
  ) async {
    const failure = 'the download is not the one that was confirmed';
    final transport = _Scripted({
      'GET /api/external-agents/registry': Response(
        status: 200,
        body: jsonEncode(
          _registry([
            _agent('gemini', 'Gemini CLI', version: '2026.11.0'),
            _agent('goose', 'goose', version: '1.3.0'),
          ]),
        ),
      ),
      'POST /api/external-agents/registry/install': Response(
        status: 200,
        body: jsonEncode(_installProgress('downloading')),
      ),
      'GET /api/external-agents/registry/install': Response(
        status: 200,
        body: jsonEncode(_installProgress('failed', error: failure)),
      ),
    });
    final model = await open(transport);
    await pump(tester, sheet(model));

    await tapAt(tester, find.text('Gemini CLI'));
    await tapAt(tester, find.text('Install Gemini CLI 2026.11.0'));
    await tester.pump(const Duration(milliseconds: 200));
    await tester.pumpAndSettle();

    // The failure is drawn, and the row that failed may be installed again
    // beside it: an install that ended blocks nothing.
    expect(find.text(failure), findsOneWidget);
    expect(enabled(tester, 'Install Gemini CLI 2026.11.0'), isTrue);
    await tapAt(tester, find.text('Install Gemini CLI 2026.11.0'));
    expect(
      to(transport, 'POST', '/api/external-agents/registry/install'),
      hasLength(2),
    );

    // And another agent's press is enabled and sends, rather than the sheet
    // dying with the failed install.
    await tester.pump(const Duration(milliseconds: 200));
    await tester.pumpAndSettle();
    await tapAt(tester, find.text('Back to the list'));
    await tapAt(tester, row('goose'));
    expect(enabled(tester, 'Install goose 1.3.0'), isTrue);
    await tapAt(tester, find.text('Install goose 1.3.0'));

    final installs = to(
      transport,
      'POST',
      '/api/external-agents/registry/install',
    );
    expect(installs, hasLength(3));
    expect((installs.last.body! as dynamic).id, 'goose');
  });

  testWidgets('each row state says its own words', (tester) async {
    final model = AgentRegistryModel.fixture(
      const [
        RegistryRow(
          id: 'goose',
          name: 'goose',
          version: '1.3.0',
          description: 'A local agent',
          authors: ['Block'],
          repository: 'https://github.com/block/goose',
          license: 'Apache-2.0',
          licenseURL: 'https://www.apache.org/licenses/LICENSE-2.0',
          state: RegistryRowState.update,
          archive: _archive,
          sha256: _sum,
          installed: '1.2.0',
          previous: '1.1.0',
        ),
        RegistryRow(
          id: 'opencode',
          name: 'OpenCode',
          version: '0.9.4',
          description: 'An agent in your terminal',
          state: RegistryRowState.installed,
          installed: '0.9.4',
        ),
        RegistryRow(
          id: 'gemini',
          name: 'Gemini CLI',
          version: '2026.11.0',
          description: 'Gemini, over the protocol',
          state: RegistryRowState.installable,
          archive: _archive,
          sha256: _sum,
        ),
        RegistryRow(
          id: 'amp',
          name: 'Amp',
          version: '0.4.1',
          description: 'A command an agent runs from',
          state: RegistryRowState.byHand,
          command: 'npx @sourcegraph/amp-acp',
        ),
        RegistryRow(
          id: 'zed',
          name: 'Zed agent',
          version: '0.31.0',
          description: 'No checksum listed',
          state: RegistryRowState.noChecksum,
          archive: _archive,
        ),
        RegistryRow(
          id: 'aider',
          name: 'Aider',
          version: '0.88.0',
          description: 'Built for another machine',
          state: RegistryRowState.noBuild,
        ),
        RegistryRow(
          id: 'claude',
          name: 'Claude Code',
          version: '2.0.5',
          description: 'Signed in with your own plan',
          state: RegistryRowState.signsInItself,
        ),
      ],
      fetchedAt: shellNow.subtract(const Duration(minutes: 4)),
      platform: 'linux-x86_64',
    );
    await pump(tester, sheet(model));

    // The list's values are the words of step 2, one per state.
    expect(find.text('Update to 1.3.0'), findsOneWidget);
    expect(find.text('Installed 0.9.4'), findsOneWidget);
    expect(find.text('Install'), findsOneWidget);
    expect(find.text('Run by hand'), findsOneWidget);
    expect(find.text('No checksum'), findsOneWidget);
    expect(find.text('Not for this machine'), findsOneWidget);
    expect(find.text('Signs in itself'), findsOneWidget);
    // And the age of the fetch it was read at, with Refresh beside it.
    expect(find.text('Fetched 4m ago'), findsOneWidget);
    expect(find.text('Refresh'), findsOneWidget);

    // A run by hand names the command, and the two choices stay two.
    await tapAt(tester, find.text('Amp'));
    expect(find.text('npx @sourcegraph/amp-acp'), findsOneWidget);
    expect(find.text('Then add it with Custom agent.'), findsOneWidget);
    await tapAt(tester, find.text('Back to the list'));

    // A download Marshal cannot check says so, and does not offer a press.
    await tapAt(tester, find.text('Zed agent'));
    expect(find.textContaining('Marshal cannot tell'), findsOneWidget);
    expect(find.textContaining('Install Zed agent'), findsNothing);
    await tapAt(tester, find.text('Back to the list'));

    // One that signs in itself is the person's to install.
    await tapAt(tester, find.text('Claude Code'));
    expect(find.textContaining('Claude Code is yours'), findsOneWidget);
    await tapAt(tester, find.text('Back to the list'));

    // One with no build here names the platform it looked at.
    await tapAt(tester, find.text('Aider'));
    expect(find.textContaining('linux-x86_64'), findsOneWidget);
    await tapAt(tester, find.text('Back to the list'));

    // One already installed says which version Marshal put there.
    await tapAt(tester, find.text('OpenCode'));
    expect(find.text('Marshal installed version 0.9.4.'), findsOneWidget);
    await tapAt(tester, find.text('Back to the list'));
  });

  testWidgets('the search and the two choices narrow the rows', (tester) async {
    final model = AgentRegistryModel.fixture(
      const [
        RegistryRow(
          id: 'goose',
          name: 'goose',
          version: '1.3.0',
          description: 'A local agent',
          state: RegistryRowState.installable,
          archive: _archive,
          sha256: _sum,
        ),
        RegistryRow(
          id: 'aider',
          name: 'Aider',
          version: '0.88.0',
          description: 'Built for another machine',
          state: RegistryRowState.noBuild,
        ),
      ],
      fetchedAt: shellNow,
      platform: 'linux-x86_64',
    );
    await pump(tester, sheet(model));

    await tester.enterText(find.byType(EditableText), 'goose');
    await tester.pumpAndSettle();
    expect(row('goose'), findsOneWidget);
    expect(row('Aider'), findsNothing);

    // Nothing matches: one sentence, and the way back to every agent.
    await tester.enterText(find.byType(EditableText), 'nothing at all');
    await tester.pumpAndSettle();
    expect(find.text('No agent matches.'), findsOneWidget);

    await tapAt(tester, find.text('Show every agent'));
    expect(row('goose'), findsOneWidget);
    expect(row('Aider'), findsOneWidget);
  });

  testWidgets('an update keeps what the person set, and says so', (
    tester,
  ) async {
    final model = AgentRegistryModel.fixture(
      const [
        RegistryRow(
          id: 'goose',
          name: 'goose',
          version: '1.3.0',
          description: 'A local agent',
          authors: ['Block'],
          repository: 'https://github.com/block/goose',
          state: RegistryRowState.update,
          archive: _archive,
          sha256: _sum,
          installed: '1.2.0',
          previous: '1.1.0',
        ),
      ],
      fetchedAt: shellNow,
      platform: 'linux-x86_64',
    );
    await pump(tester, sheet(model));

    await tapAt(tester, find.text('goose'));
    expect(
      find.text(
        'Your settings for it are kept. Version 1.2.0 stays, to go '
        'back to.',
      ),
      findsOneWidget,
    );
    expect(find.text('Update to 1.3.0'), findsOneWidget);
    expect(
      find.textContaining('It will run on studio as you.'),
      findsOneWidget,
    );
  });

  testWidgets('the words about the checksum never say verified or safe', (
    tester,
  ) async {
    final model = AgentRegistryModel.fixture(
      const [
        RegistryRow(
          id: 'gemini',
          name: 'Gemini CLI',
          version: '2026.11.0',
          description: 'Gemini, over the protocol',
          state: RegistryRowState.installable,
          archive: _archive,
          sha256: _sum,
        ),
        RegistryRow(
          id: 'zed',
          name: 'Zed agent',
          version: '0.31.0',
          description: 'No checksum listed',
          state: RegistryRowState.noChecksum,
          archive: _archive,
        ),
      ],
      fetchedAt: shellNow,
      platform: 'linux-x86_64',
    );
    await pump(tester, sheet(model));
    await tapAt(tester, find.text('Gemini CLI'));

    // What Marshal checks is that the file is the one the registry lists, and
    // nothing about what the program does. No word here claims more.
    expect(
      find.textContaining(
        'Marshal checks that the download is the one the '
        'registry lists.',
      ),
      findsOneWidget,
    );
    final said = [
      for (final text in tester.widgetList<Text>(find.byType(Text)))
        if (text.data != null) text.data!.toLowerCase(),
    ];
    for (final word in const ['verified', 'safe']) {
      expect(
        [
          for (final line in said)
            if (line.contains(word)) line,
        ],
        isEmpty,
        reason: 'the sheet says "$word", which it must never claim',
      );
    }

    await tapAt(tester, find.text('Back to the list'));
    await tapAt(tester, find.text('Zed agent'));
    expect(
      find.textContaining('so Marshal cannot tell that it got the right file'),
      findsOneWidget,
    );
  });

  testWidgets('a read that failed keeps the rows it had, and marks them', (
    tester,
  ) async {
    final transport = _Scripted({
      'GET /api/external-agents/registry': Response(
        status: 200,
        body: jsonEncode(
          _registry([_agent('goose', 'goose', state: 'installable')]),
        ),
      ),
      'POST /api/external-agents/registry/fetch': const Response(
        status: 502,
        body: '{"error":"the registry could not be reached"}',
      ),
    });
    final model = await open(transport);
    await pump(tester, sheet(model));

    await tapAt(tester, find.text('Refresh'));
    // The last registry is still there, plainly marked.
    expect(find.text('goose'), findsOneWidget);
    expect(find.byType(StateMessage), findsOneWidget);
  });
}

/// The moment the fixtures measure an age against.
final shellNow = DateTime.utc(2026, 11, 17, 4, 12);
