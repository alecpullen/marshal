import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/bots_model.dart';
import 'package:marshal_app/src/model/inbox_model.dart' as inbox;
import 'package:marshal_app/src/model/section_model.dart' show SaveState;
import 'package:marshal_app/src/ui/automations/bots_tab.dart';
import 'package:marshal_app/src/ui/automations/review_draft_sheet.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../model/support.dart';

/// The one project the scripted bridge has registered.
const _project = '/home/u/marshal';

/// A transport that answers canned routes and records what was asked.
class _Scripted implements Transport {
  _Scripted(this._replies);

  final Map<String, Response> _replies;
  final requests = <Request>[];

  /// Every registered project's settings document, by root, and how many
  /// times each was written: the version its ETag names.
  final documents = <String, Map<String, dynamic>>{};
  final _versions = <String, int>{};

  /// Runs before a settings read is answered, once: how a test changes the
  /// fleet while a read is in flight.
  Future<void> Function()? beforeSettings;

  List<Request> get writes => [
    for (final request in requests)
      if (request.method == 'PUT') request,
  ];

  /// Another client's write: the document, and a version nobody here has read.
  void writeElsewhere(String root, Map<String, dynamic> document) {
    documents[root] = document;
    _versions[root] = (_versions[root] ?? 0) + 1;
  }

  String _tag(String root) => '"${_versions[root] ?? 0}"';

  /// The settings routes, as web/bridge/projects.go answers them: a document
  /// is looked up by its `root`, a write is conditional on the ETag it was
  /// read with, and a root that names no project is refused in these words.
  Future<Response> _settings(Request request) async {
    final hook = beforeSettings;
    beforeSettings = null;
    await hook?.call();
    final root = request.query['root'] ?? '';
    if (!documents.containsKey(root)) {
      throw BridgeFailure(
        400,
        jsonEncode({
          'error':
              'bridge: invalid project settings: $root is not a registered '
              'project',
        }),
      );
    }
    if (request.method == 'PUT') {
      if (request.headers['If-Match'] != _tag(root)) {
        throw BridgeFailure(
          412,
          jsonEncode({
            'error': 'project settings changed since the If-Match ETag',
          }),
        );
      }
      writeElsewhere(
        root,
        jsonDecode(jsonEncode(request.body)) as Map<String, dynamic>,
      );
    }
    return Response(
      status: 200,
      headers: {'etag': _tag(root)},
      body: jsonEncode(documents[root]),
    );
  }

  @override
  Future<Response> send(Request request) async {
    requests.add(request);
    if (request.path == '/api/projects/settings') return _settings(request);
    return _replies['${request.method} ${request.path}'] ??
        Response(status: 404, body: jsonEncode({'error': 'no canned route'}));
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}

/// The Bots section of Automations (F7 decision 4): what Post, Send to the
/// author and Discard post, that Discard confirms first, that the CI fixer's
/// rule is text and not a setting, and that a held draft is an ask.
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  Map<String, Object?> draftJson({
    String status = 'draft',
    List<Map<String, Object?>>? findings,
  }) => {
    'id': 'd-1',
    'repoId': 'acme/widgets',
    'number': 42,
    'title': 'Make the scan report a file it cannot read',
    'headSha': '9f1ad475',
    'findings':
        findings ??
        [
          {
            'id': 'f-1',
            'severity': 'blocking',
            'path': 'internal/repo/scan.go',
            'line': 42,
            'title': 'The scan drops a file it cannot read',
            'body': 'A permission error ends the walk.',
          },
        ],
    'summary': 'One blocking finding.',
    'status': status,
    'createdAt': '2026-11-17T03:00:00Z',
  };

  /// Two repositories a bot can act on, and one that names no forge.
  List<Object?> reposJson() => [
    for (final (id, forge) in const [
      ('acme/widgets', 'github'),
      ('acme/gadgets', 'gitea'),
      ('plain', null),
    ])
      {
        'id': id,
        'url': 'https://example.com/$id.git',
        'ownerId': 'owner-1',
        'forge': ?forge,
      },
  ];

  Map<String, dynamic> settingsJson() => {
    'automations': {
      'reviewBot': {
        'enabled': true,
        'repoId': 'acme/widgets',
        'skipDrafts': true,
        'autoPost': false,
      },
      'ciFixer': {
        'enabled': true,
        'repoId': 'acme/widgets',
        'branches': ['main'],
        'push': false,
      },
    },
  };

  List<Object?> historyJson() => [
    {
      'id': 'c-1',
      'repoId': 'acme/widgets',
      'branch': 'main',
      'sha': '9f1ad475',
      'check': 'go',
      'status': 'fixed',
      'reason': 'a nil dereference in the parser',
      'prUrl': 'https://github.com/you/r/pull/9',
      'agentId': 'agent-3',
      'costUsd': 0.42,
      'createdAt': '2026-11-17T03:10:00Z',
    },
  ];

  _Scripted transportFor({
    Map<String, Object?>? draft,
    Response? post,
    Response? put,
    Response? send,
    Response? discard,
  }) => _Scripted({
    'GET /api/repos': Response(status: 200, body: jsonEncode(reposJson())),
    'GET /api/automations/review/drafts': Response(
      status: 200,
      body: jsonEncode({
        'drafts': [draft ?? draftJson()],
      }),
    ),
    'GET /api/automations/ci/history': Response(
      status: 200,
      body: jsonEncode({'history': historyJson()}),
    ),
    'POST /api/automations/review/drafts/d-1/post': ?post,
    'PUT /api/automations/review/drafts/d-1': ?put,
    'POST /api/automations/review/drafts/d-1/send-to-author': ?send,
    'POST /api/automations/review/drafts/d-1/discard': ?discard,
  })..documents[_project] = settingsJson();

  Future<BotsModel> modelFor(
    _Scripted transport, {
    void Function()? onWrote,
    List<String> projects = const [_project],
  }) async {
    final model = BotsModel(
      BridgeClient(transport),
      projects: projects,
      now: now,
      onWrote: onWrote,
    );
    addTearDown(model.dispose);
    await model.load();
    return model;
  }

  Future<void> pump(
    WidgetTester tester,
    BotsModel model, {
    ValueChanged<String>? onOpenAgent,
  }) async {
    tester.view.physicalSize = const Size(1000, 1000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: BotsTab(model: model, onOpenAgent: onOpenAgent),
      ),
    );
  }

  /// Opens the review bot's detail and then its held draft.
  Future<void> openDraft(WidgetTester tester) async {
    await tester.tap(find.text('The review bot'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Make the scan report a file it cannot read'));
    await tester.pumpAndSettle();
  }

  /// The input of the [index]th [Field] labelled [label].
  Finder inputFor(String label, [int index = 0]) => find
      .descendant(
        of: find.ancestor(of: find.text(label), matching: find.byType(Field)),
        matching: find.byType(EditableText),
      )
      .at(index);

  Future<void> enterField(
    WidgetTester tester,
    Finder finder,
    String text,
  ) async {
    await tester.ensureVisible(finder);
    await tester.pumpAndSettle();
    await tester.enterText(finder, text);
    await tester.pump();
  }

  /// Scrolls [finder] into view and taps it.
  Future<void> tapVisible(WidgetTester tester, Finder finder) async {
    await tester.ensureVisible(finder);
    await tester.pumpAndSettle();
    await tester.tap(finder);
    await tester.pumpAndSettle();
  }

  test('the section reads its project from the bridge', () async {
    final transport = transportFor();
    final model = await modelFor(transport);

    expect(model.error, isNull);
    expect(model.items.map((bot) => bot.kind), BotKind.values);
    expect(model.items.every((bot) => bot.enabled), isTrue);
    expect(model.drafts.single.id, 'd-1');
    expect(model.items.last.history.single.id, 'c-1');

    Map<String, String> queryOf(String path) =>
        transport.requests.singleWhere((request) => request.path == path).query;
    expect(queryOf('/api/projects/settings'), {'root': _project});
    expect(queryOf('/api/automations/review/drafts'), {
      'project': _project,
      'status': 'draft',
    });
    expect(queryOf('/api/automations/ci/history'), {'project': _project});
  });

  testWidgets('post posts the draft', (tester) async {
    final transport = transportFor(
      post: Response(
        status: 200,
        body: jsonEncode(draftJson(status: 'posted')),
      ),
    );
    final model = await modelFor(transport);
    await pump(tester, model);
    await openDraft(tester);

    await tester.tap(find.text('Post'));
    await tester.pumpAndSettle();

    final posts = [
      for (final request in transport.requests)
        if (request.method == 'POST' &&
            request.path == '/api/automations/review/drafts/d-1/post')
          request,
    ];
    expect(posts, hasLength(1));
    expect(find.textContaining('Posted'), findsOneWidget);
  });

  testWidgets('send to author posts', (tester) async {
    final transport = transportFor(
      send: const Response(status: 200, body: '{}'),
    );
    final model = await modelFor(transport);
    await pump(tester, model);
    await openDraft(tester);

    await tester.tap(find.text('Send to the author’s agent'));
    await tester.pumpAndSettle();

    final sends = [
      for (final request in transport.requests)
        if (request.method == 'POST' &&
            request.path == '/api/automations/review/drafts/d-1/send-to-author')
          request,
    ];
    expect(sends, hasLength(1));
    expect((sends.single.body! as Map)['findingIds'], ['f-1']);
  });

  testWidgets('discard confirms', (tester) async {
    final transport = transportFor(
      discard: const Response(status: 200, body: '{}'),
    );
    final model = await modelFor(transport);
    await pump(tester, model);
    await openDraft(tester);

    await tester.tap(find.text('Discard'));
    await tester.pumpAndSettle();
    expect(find.text('Discard this review of #42?'), findsOneWidget);
    expect(
      transport.requests.where((request) => request.method == 'POST'),
      isEmpty,
    );

    await tester.tap(find.text('Discard it'));
    await tester.pumpAndSettle();
    expect(
      transport.requests.where(
        (request) =>
            request.method == 'POST' &&
            request.path == '/api/automations/review/drafts/d-1/discard',
      ),
      hasLength(1),
    );
    expect(model.drafts, isEmpty);
  });

  testWidgets('the fixer’s rule is shown and not editable', (tester) async {
    final transport = transportFor();
    final model = await modelFor(transport);
    await pump(tester, model);

    await tester.tap(find.text('The CI fixer'));
    await tester.pumpAndSettle();
    expect(
      find.textContaining('never deletes, skips or disables a test'),
      findsOneWidget,
    );
    // The rule is text, not a setting: no row or field of the form names it.
    for (final rows in tester.widgetList<Rows>(find.byType(Rows))) {
      for (final item in rows.rows) {
        expect(item.name, isNot(contains('test')));
      }
    }
    for (final field in tester.widgetList<Field>(find.byType(Field))) {
      expect(field.label, isNot(contains('test')));
    }
  });

  test('posting a draft reports the write', () async {
    final transport = transportFor(
      post: Response(
        status: 200,
        body: jsonEncode(draftJson(status: 'posted')),
      ),
    );
    var writes = 0;
    final model = await modelFor(transport, onWrote: () => writes++);

    await model.postDraft(model.drafts.single);

    expect(writes, 1);
  });

  test('a refused post reports nothing', () async {
    final transport = transportFor(
      post: Response(
        status: 409,
        body: jsonEncode({'error': 'this review is already posted'}),
      ),
    );
    var writes = 0;
    final model = await modelFor(transport, onWrote: () => writes++);

    await expectLater(
      model.postDraft(model.drafts.single),
      throwsA(isA<BridgeFailure>()),
    );

    expect(writes, 0);
  });

  test('a held draft is an ask', () async {
    final fixture = await ModelFixture.start([FixtureHost(name: 'local')]);
    await fixture.refresh();
    final model = inbox.InboxModel(fixture.store, client: fixture.clientFor);
    addTearDown(model.dispose);

    model.showHeldDrafts('local', [
      ReviewDraft(
        id: 'd-1',
        repoID: 'acme/widgets',
        number: 42,
        title: 'Make the scan report a file it cannot read',
        headSHA: '9f1ad475',
        findings: const [
          Finding(id: 'f-1', severity: 'blocking', title: 'A blocking one'),
        ],
        summary: 'One blocking finding.',
        status: 'draft',
        createdAt: '2026-11-17T03:00:00Z',
      ),
    ]);

    final ask = model.asks.single;
    expect(ask.kind, inbox.AskKind.reviewDraft);
    expect(ask.id, 'd-1');
    expect(ask.title, 'Make the scan report a file it cannot read');
    expect(ask.actions.first.label, 'Post');
    expect(ask.actions.first.primary, isTrue);
    expect(
      ask.actions.map((action) => action.label),
      containsAll(['Post', 'Send to the author’s agent', 'Discard']),
    );
  });

  const other = '/home/u/gadgets';

  testWidgets('every project’s bots are listed under its name', (tester) async {
    final transport = transportFor()..documents[other] = {'intake': {}};
    final model = await modelFor(transport, projects: [_project, other]);
    await pump(tester, model);

    expect(model.items, hasLength(4));
    expect(
      [
        for (final label in tester.widgetList<Label>(find.byType(Label)))
          label.text,
      ],
      ['marshal', 'gadgets'],
    );
    expect(model.items.first.enabled, isTrue);
    expect(model.items.last.enabled, isFalse);
  });

  test('two projects of one name are told apart by their roots', () async {
    const twin = '/srv/marshal';
    final transport = transportFor()..documents[twin] = {'intake': {}};
    final model = await modelFor(
      transport,
      projects: [
        _project,
        twin,
        other,
      ].where(transport.documents.containsKey).toList(),
    );

    expect(model.projectLabel(_project), _project);
    expect(model.projectLabel(twin), twin);
  });

  test('a project that arrives late is read', () async {
    final transport = transportFor();
    final model = await modelFor(transport, projects: const []);
    expect(model.items, isEmpty);
    expect(
      transport.requests,
      isEmpty,
      reason: 'nothing is asked of no project',
    );

    await model.setProjects(const [_project]);
    expect(model.items, hasLength(2));

    final asked = transport.requests.length;
    await model.setProjects(const [_project]);
    expect(
      transport.requests,
      hasLength(asked),
      reason: 'the list is the same',
    );
  });

  test('projects that change during a read are read again', () async {
    final transport = transportFor()..documents[other] = {'intake': {}};
    final model = BotsModel(
      BridgeClient(transport),
      projects: const [_project],
      now: now,
    );
    addTearDown(model.dispose);
    transport.beforeSettings = () => model.setProjects(const [other]);

    await model.load();

    expect({for (final bot in model.items) bot.project}, {other});
  });

  test('a project removed during a read is not a failure', () async {
    final transport = transportFor()..documents[other] = {'intake': {}};
    final model = BotsModel(
      BridgeClient(transport),
      projects: const [_project, other],
      now: now,
    );
    addTearDown(model.dispose);
    transport.beforeSettings = () async {
      transport.documents.remove(other);
      await model.setProjects(const [_project]);
    };

    await model.load();

    expect(model.error, isNull);
    expect({for (final bot in model.items) bot.project}, {_project});
  });

  test('a save changes the bot’s own key and nothing else', () async {
    final transport = transportFor();
    final document = jsonDecode(
      jsonEncode({
        ...settingsJson(),
        'workspace': 'go',
        'aKeyThisBuildDoesNotKnow': {'kept': true},
      }),
    ) as Map<String, dynamic>;
    ((document['automations'] as Map)['reviewBot'] as Map).addAll(
      <String, dynamic>{
        'labels': ['ready'],
        'routing': {'main': 'local'},
        'aBotKeyThisBuildDoesNotKnow': 7,
      },
    );
    transport.documents[_project] = document;
    final model = await modelFor(transport);

    final bot = model.items.first;
    model.edit(bot);
    model.change(bot.change(autoPost: true, labels: const []));
    await model.save();

    expect(model.saveState, SaveState.clean);
    final stored = transport.documents[_project]!;
    expect(stored['workspace'], 'go');
    expect(stored['aKeyThisBuildDoesNotKnow'], {'kept': true});
    final automations = stored['automations'] as Map;
    expect(
      automations['ciFixer'],
      (settingsJson()['automations'] as Map)['ciFixer'],
    );
    final review = automations['reviewBot'] as Map;
    expect(review['autoPost'], isTrue);
    expect(review['routing'], {'main': 'local'});
    expect(review['aBotKeyThisBuildDoesNotKnow'], 7);
    expect(review['labels'], isEmpty, reason: 'an emptied list is written');
    expect(model.items.first.review.autoPost, isTrue);
    expect(model.items.first.drafts, hasLength(1), reason: 'the work is kept');
  });

  test('a second save names the version the first one left', () async {
    final transport = transportFor();
    final model = await modelFor(transport);
    for (final bot in model.items) {
      model.edit(bot);
      model.change(bot.change(enabled: false));
      await model.save();
      expect(model.saveState, SaveState.clean);
    }
    final automations = transport.documents[_project]!['automations'] as Map;
    expect((automations['reviewBot'] as Map)['enabled'], isFalse);
    expect((automations['ciFixer'] as Map)['enabled'], isFalse);
  });

  test(
    'a save over a change made elsewhere is stale and loses nothing',
    () async {
      final transport = transportFor();
      final model = await modelFor(transport);
      final bot = model.items.first;
      model.edit(bot);
      model.change(bot.change(skipDrafts: false));
      transport.writeElsewhere(_project, {
        ...settingsJson(),
        'workspace': 'node',
      });

      await model.save();
      expect(model.saveState, SaveState.stale);
      expect(transport.documents[_project]!['workspace'], 'node');

      await model.reloadAfterStale();
      await model.save();
      expect(model.saveState, SaveState.clean);
      final stored = transport.documents[_project]!;
      expect(stored['workspace'], 'node', reason: 'the other change survives');
      expect(
        ((stored['automations'] as Map)['reviewBot'] as Map)['skipDrafts'],
        isFalse,
      );
    },
  );

  test(
    'a save does not bring back a draft discarded while it was edited',
    () async {
      final transport = transportFor(
        discard: const Response(status: 200, body: '{}'),
      );
      final model = await modelFor(transport);
      final bot = model.items.first;
      model.edit(bot);
      model.change(bot.change(skipDrafts: false));
      await model.discardDraft(bot.drafts.single);
      await model.save();

      expect(model.drafts, isEmpty);
    },
  );

  for (final (what, edit, words) in <(String, Bot Function(Bot), String)>[
    ('no repository', (bot) => bot.change(repoID: ''), 'Choose a repository'),
    (
      'no branch',
      (bot) => bot.change(branches: const []),
      'at least one branch',
    ),
    ('nowhere to push', (bot) => bot.change(push: true), 'pushed straight to'),
    ('a word for minutes', (bot) => bot.change(minutes: 'ten'), 'minutes'),
    ('a word for dollars', (bot) => bot.change(spend: 'lots'), 'dollars'),
    ('endless dollars', (bot) => bot.change(spend: 'Infinity'), 'dollars'),
  ]) {
    test('a fixer with $what is refused and not sent', () async {
      final transport = transportFor();
      final model = await modelFor(transport);
      final bot = model.items.last;
      model.edit(bot);
      model.change(edit(bot));
      await model.save();

      expect(model.saveState, SaveState.failed);
      expect(model.saveError, contains(words));
      expect(transport.writes, isEmpty);
    });
  }

  test('the fixer’s limits are written, and cleared', () async {
    final transport = transportFor();
    final model = await modelFor(transport);
    Map<dynamic, dynamic> stored() =>
        (transport.documents[_project]!['automations'] as Map)['ciFixer']
            as Map;

    model.edit(model.items.last);
    model.change(model.items.last.change(minutes: '30', spend: '2.5'));
    await model.save();
    expect((stored()['maxMinutes'], stored()['maxUsd']), (30, 2.5));
    expect((model.items.last.minutes, model.items.last.spend), ('30', '2.5'));

    model.edit(model.items.last);
    model.change(model.items.last.change(minutes: '', spend: ''));
    await model.save();
    expect((stored()['maxMinutes'], stored()['maxUsd']), (0, 0));
  });

  testWidgets('a bot is turned on from its detail', (tester) async {
    final transport = transportFor();
    transport.documents[_project] = {
      'intake': {'repoId': 'acme/gadgets'},
    };
    final model = await modelFor(transport);
    await pump(tester, model);

    await tester.tap(find.text('The review bot'));
    await tester.pumpAndSettle();
    expect(find.text('The review bot · marshal'), findsOneWidget);
    expect(find.text('Choose a repository'), findsOneWidget);
    await tester.tap(find.text('Review pull requests'));
    await tester.pumpAndSettle();
    expect(
      find.text('acme/gadgets'),
      findsOneWidget,
      reason: 'the repository its issues come from is offered before a save',
    );
    expect(transport.writes, isEmpty, reason: 'nothing is sent before Save');
    await tester.tap(find.text('Save'));
    await tester.pumpAndSettle();

    final review =
        (transport.documents[_project]!['automations'] as Map)['reviewBot']
            as Map;
    expect((review['enabled'], review['repoId']), (true, 'acme/gadgets'));
    expect(find.text('1 review waits for you'), findsOneWidget);
  });

  testWidgets('only a repository that names its forge is offered', (
    tester,
  ) async {
    final model = await modelFor(transportFor());
    await pump(tester, model);
    await tester.tap(find.text('The review bot'));
    await tester.pumpAndSettle();

    final menu = tester.widget<Menu>(find.byType(Menu));
    expect(
      [for (final choice in menu.choices) choice.name],
      ['acme/widgets', 'acme/gadgets'],
    );
  });

  testWidgets('automatic fixing is set in the fixer’s detail', (tester) async {
    final transport = transportFor();
    final model = await modelFor(transport);
    await pump(tester, model);
    await tester.tap(find.text('The CI fixer'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Automatic fixing'));
    await tester.pumpAndSettle();
    await tester.ensureVisible(find.text('Save'));
    await tester.tap(find.text('Save'));
    await tester.pumpAndSettle();

    final automations = transport.documents[_project]!['automations'] as Map;
    expect(automations['autoFix'], isTrue);
  });

  test('two projects on one repository are said to be rivals', () async {
    final transport = transportFor()..documents[other] = settingsJson();
    final model = await modelFor(transport, projects: [_project, other]);

    expect(model.rivalOf(model.items.first), other);
    expect(model.rivalOf(model.items.first.change(enabled: false)), isNull);
    expect(
      model.rivalOf(model.items.first.change(repoID: 'acme/gadgets')),
      isNull,
    );
  });

  testWidgets('editing a held review updates it in place', (tester) async {
    final findings = [
      {
        'id': 'f-1',
        'severity': 'blocking',
        'path': 'internal/repo/scan.go',
        'line': 42,
        'title': 'The scan drops a file it cannot read',
        'body': 'A permission error ends the walk.',
      },
      {
        'id': 'f-2',
        'severity': 'nit',
        'path': 'internal/repo/walk.go',
        'line': 7,
        'title': 'Second finding',
        'body': 'Something small.',
      },
    ];
    final edited = draftJson(
      findings: [
        {
          'id': 'f-1',
          'severity': 'should-fix',
          'path': 'internal/repo/scan.go',
          'line': 42,
          'title': 'The scan now reports unreadable files',
          'body': 'A permission error is reported now.',
        },
      ],
    )..['summary'] = 'Updated summary.';
    final transport = transportFor(
      draft: draftJson(findings: findings),
      put: Response(status: 200, body: jsonEncode(edited)),
    );
    var writes = 0;
    final model = await modelFor(transport, onWrote: () => writes++);
    await pump(tester, model);
    await openDraft(tester);

    await tapVisible(tester, find.text('Edit'));
    await enterField(
      tester,
      inputFor('Title'),
      'The scan now reports unreadable files',
    );
    await enterField(
      tester,
      inputFor('Body'),
      'A permission error is reported now.',
    );
    await tapVisible(tester, find.text('Should fix').first);
    await tapVisible(tester, find.text('Remove finding').last);
    await enterField(tester, inputFor('Summary'), 'Updated summary.');
    await tapVisible(tester, find.text('Save the edit'));

    final puts = [
      for (final request in transport.requests)
        if (request.method == 'PUT' &&
            request.path == '/api/automations/review/drafts/d-1')
          request,
    ];
    expect(puts, hasLength(1));
    final body = puts.single.body! as Map;
    expect(body['summary'], 'Updated summary.');
    final sent = body['findings'] as List;
    expect(sent, hasLength(1));
    final finding = sent.single as Finding;
    expect(finding.id, 'f-1');
    expect(finding.title, 'The scan now reports unreadable files');
    expect(finding.body, 'A permission error is reported now.');
    expect(finding.severity, 'should-fix');
    expect(finding.path, 'internal/repo/scan.go');
    expect(finding.line, 42);

    expect(writes, 1);
    // The live draft shows the edit at once, without leaving the view.
    expect(find.text('Updated summary.'), findsOneWidget);
    expect(find.text('The scan now reports unreadable files'), findsOneWidget);
    expect(find.text('A permission error is reported now.'), findsOneWidget);
    expect(find.text('Second finding'), findsNothing);
    expect(find.text('Back to the bot'), findsOneWidget);
    expect(find.text('Edit'), findsOneWidget);
  });

  testWidgets('cancelling an edit sends nothing and restores the review', (
    tester,
  ) async {
    final transport = transportFor();
    final model = await modelFor(transport);
    await pump(tester, model);
    await openDraft(tester);

    await tapVisible(tester, find.text('Edit'));
    await enterField(tester, inputFor('Title'), 'Changed title');
    await enterField(tester, inputFor('Summary'), 'Changed summary.');
    await tapVisible(
      tester,
      find.descendant(
        of: find.byType(ReviewDraftView),
        matching: find.text('Cancel'),
      ),
    );

    expect(
      transport.requests.where((request) => request.method == 'PUT'),
      isEmpty,
    );
    expect(find.text('The scan drops a file it cannot read'), findsOneWidget);
    expect(find.text('One blocking finding.'), findsOneWidget);
    expect(find.text('Changed title'), findsNothing);
    expect(find.text('Changed summary.'), findsNothing);
    expect(find.text('Edit'), findsOneWidget);
  });

  testWidgets('posting a draft settles it in place', (tester) async {
    final posted = draftJson(status: 'posted')
      ..['reviewUrl'] = 'https://github.com/you/r/pull/42#review-1';
    final transport = transportFor(
      post: Response(status: 200, body: jsonEncode(posted)),
    );
    final model = await modelFor(transport);
    await pump(tester, model);
    await openDraft(tester);

    await tapVisible(tester, find.text('Post'));

    Btn button(String label) =>
        tester.widget<Btn>(find.widgetWithText(Btn, label));
    expect(find.text('Back to the bot'), findsOneWidget);
    expect(
      find.text('https://github.com/you/r/pull/42#review-1'),
      findsOneWidget,
    );
    expect(button('Post').onTap, isNull);
    expect(button('Edit').onTap, isNull);
    expect(button('Discard').onTap, isNull);
  });

  testWidgets('a CI fixer run opens in place with its cost and agent', (
    tester,
  ) async {
    final transport = transportFor();
    final model = await modelFor(transport);
    String? opened;
    await pump(tester, model, onOpenAgent: (id) => opened = id);

    await tester.tap(find.text('The CI fixer'));
    await tester.pumpAndSettle();
    expect(find.textContaining('\$0.42'), findsOneWidget);

    await tapVisible(tester, find.text('go'));

    expect(find.text('go · fixed'), findsOneWidget);
    expect(find.text('https://github.com/you/r/pull/9'), findsOneWidget);
    expect(find.textContaining('\$0.42'), findsOneWidget);
    await tapVisible(tester, find.text('Open agent'));
    expect(opened, 'agent-3');

    await tapVisible(tester, find.text('Back to the bot'));
    expect(find.text('RECENT RUNS'), findsOneWidget);
  });
}
