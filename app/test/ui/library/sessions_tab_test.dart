import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart'
    show
        PutMarshalAccessDefaultRequest,
        PutMarshalAccessOverrideRequest,
        PutMarshalSelectionRequest;
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/session_access_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/library/sessions_tab.dart';

/// A transport that answers canned routes and records what was asked. A route
/// may carry several answers: they are given in turn, and the last one repeats,
/// so a page that reads the same route again after a conflict sees what the
/// second read holds.
class _Scripted implements Transport {
  _Scripted(this._replies);

  final Map<String, List<Response>> _replies;
  final requests = <Request>[];
  final _taken = <String, int>{};

  @override
  Future<Response> send(Request request) async {
    requests.add(request);
    final key = '${request.method} ${request.path}';
    final replies = _replies[key];
    if (replies == null || replies.isEmpty) {
      return Response(
        status: 404,
        body: jsonEncode({'error': 'no canned route'}),
      );
    }
    final index = _taken[key] ?? 0;
    _taken[key] = index + 1;
    return replies[index < replies.length ? index : replies.length - 1];
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}

/// The project the fixtures are on: its factory id is what the access routes
/// key it by, and it is not its root.
const _projectId = 'p-1';
const _root = '/home/u/marshal';

Response _ok(Object body) =>
    Response(status: 200, body: body is String ? body : jsonEncode(body));

/// The `/api/projects` answer: one project with a factory id.
Response get _projects => _ok([
  {
    'root': _root,
    'available': true,
    'trust': 'trusted',
    'isolation': 'available',
    'mcpProjectId': _projectId,
  },
]);

/// One access view, in the shape the route answers.
Map<String, dynamic> _view({
  String state = 'connected',
  String defaultVersion = 'v1',
  Map<String, dynamic> defaultAccess = const {},
  String? overrideVersion,
  Map<String, dynamic>? override,
  List<String>? candidates,
  String? selectionVersion,
}) => {
  'state': state,
  'projectId': _projectId,
  'sessionId': 's-1',
  'default': {'access': defaultAccess, 'version': defaultVersion},
  'override': ?override,
  'overrideVersion': ?overrideVersion,
  'candidates': ?candidates,
  'selectionVersion': ?selectionVersion,
  'effective': {
    'read': true,
    'createDraft': true,
    'editDraft': false,
    'answerQuestion': false,
    'approveAndQueue': false,
    'approvalAuthority': 'none',
    'operate': false,
    'operateAuthority': 'none',
  },
  'editable': true,
};

/// The one session `/api/sessions` lists.
const _oneSession = {
  'sessions': [
    {'sessionId': 's-1', 'title': 'A session'},
  ],
};

void main() {
  Future<void> pump(WidgetTester tester, Widget screen) async {
    tester.view.physicalSize = const Size(1000, 1200);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: screen),
    );
    await tester.pumpAndSettle();
  }

  /// The "Off" choice of one capability's row, so a test names the row it
  /// changes rather than whichever Off the finder meets first.
  Finder choiceIn(String name, String choice) => find.descendant(
    of: find.ancestor(of: find.text(name), matching: find.byType(ChoiceRow)),
    matching: find.text(choice),
  );

  /// The choice one capability's row draws: all three buttons are always on the
  /// row, so which one is current is the widget's field, not a missing label.
  Choice choiceOf(WidgetTester tester, String name) => tester
      .widget<ChoiceRow>(
        find.ancestor(of: find.text(name), matching: find.byType(ChoiceRow)),
      )
      .choice;

  testWidgets('a project default is saved with the version it was read with', (
    tester,
  ) async {
    final transport = _Scripted({
      'GET /api/projects': [_projects],
      'GET /api/marshal/access': [_ok(_view())],
      'GET /api/sessions': [
        _ok(jsonEncode(const {'sessions': []})),
      ],
      'PUT /api/marshal/access/default': [_ok(_view())],
    });
    final model = SessionAccessModel(BridgeClient(transport));
    await model.load();

    await pump(tester, SessionsTab(model: model));
    await tester.tap(find.text(_root));
    await tester.pumpAndSettle();

    await tester.tap(choiceIn('Create a draft', 'Off'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save'));
    await tester.pumpAndSettle();

    final puts = transport.requests
        .where((request) => request.path == '/api/marshal/access/default')
        .toList();
    expect(puts, hasLength(1));
    final body = puts.single.body;
    expect(body, isA<PutMarshalAccessDefaultRequest>());
    final request = body as PutMarshalAccessDefaultRequest;
    expect(request.projectID, _projectId);
    expect(request.version, 'v1');
    expect(request.access.createDraft, isFalse);
  });

  testWidgets('a session’s override is saved for that session', (tester) async {
    final sessionView = _view(
      defaultVersion: 'd-1',
      override: {'access': <String, dynamic>{}, 'version': 'o-1'},
      overrideVersion: 'o-1',
    );
    final transport = _Scripted({
      'GET /api/projects': [_projects],
      // The project's own read first, then every session read.
      'GET /api/marshal/access': [
        _ok(_view(defaultVersion: 'd-1')),
        _ok(sessionView),
      ],
      'GET /api/sessions': [_ok(jsonEncode(_oneSession))],
      'PUT /api/marshal/access/override': [_ok(sessionView)],
    });
    final model = SessionAccessModel(BridgeClient(transport));
    await model.load();

    await pump(tester, SessionsTab(model: model));
    await tester.tap(find.text(_root));
    await tester.pumpAndSettle();
    await tester.tap(find.text('A session'));
    await tester.pumpAndSettle();

    await tester.tap(choiceIn('Create a draft', 'Off'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save the session’s access'));
    await tester.pumpAndSettle();

    final puts = transport.requests
        .where((request) => request.path == '/api/marshal/access/override')
        .toList();
    expect(puts, hasLength(1));
    final request = puts.single.body as PutMarshalAccessOverrideRequest;
    expect(request.sessionID, 's-1');
    expect(request.version, 'o-1');
    expect(request.access.createDraft, isFalse);
  });

  testWidgets('a conflicting save keeps the edit and shows the stored value', (
    tester,
  ) async {
    final transport = _Scripted({
      'GET /api/projects': [_projects],
      // The page's read, then the read that follows the refused write: the
      // layer that won is a newer version, and it sets draft creation on where
      // the layer the page read left it unset.
      'GET /api/marshal/access': [
        _ok(_view()),
        _ok(_view(defaultVersion: 'v2', defaultAccess: {'createDraft': true})),
      ],
      'GET /api/sessions': [
        _ok(jsonEncode(const {'sessions': []})),
      ],
      'PUT /api/marshal/access/default': [
        Response(status: 409, body: jsonEncode({'error': 'version'})),
      ],
    });
    final model = SessionAccessModel(BridgeClient(transport));
    await model.load();

    await pump(tester, SessionsTab(model: model));
    await tester.tap(find.text(_root));
    await tester.pumpAndSettle();

    await tester.tap(choiceIn('Create a draft', 'Off'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save'));
    await tester.pumpAndSettle();

    expect(find.textContaining('Someone else changed this'), findsOneWidget);
    // The person's choice is still on the row, and the edit is theirs to
    // discard.
    expect(choiceOf(tester, 'Create a draft'), Choice.off);
    expect(choiceIn('Create a draft', 'Off'), findsOneWidget);
    expect(find.text('Discard the edit'), findsOneWidget);
    // The value in force is the winner's, which sets the field itself.
    expect(find.text('On, set here'), findsOneWidget);

    await tester.tap(find.text('Discard the edit'));
    await tester.pumpAndSettle();
    expect(find.text('Discard the edit'), findsNothing);
    expect(find.textContaining('Someone else changed this'), findsNothing);
    // Discarding hands the rows back to the stored layer: the winner sets
    // draft creation on, so the row reads On, not the Off the person chose and
    // not the inheritance the page first read.
    expect(choiceOf(tester, 'Create a draft'), Choice.on);
    expect(find.text('On, set here'), findsOneWidget);
  });

  testWidgets('a project page edits what its own save answered with', (
    tester,
  ) async {
    final sessionView = _view(
      override: {'access': <String, dynamic>{}, 'version': 'o-1'},
      overrideVersion: 'o-1',
    );
    final transport = _Scripted({
      'GET /api/projects': [_projects],
      // The project's read, then the session rows' reads.
      'GET /api/marshal/access': [
        _ok(_view()),
        _ok(sessionView),
        _ok(sessionView),
      ],
      'GET /api/sessions': [_ok(jsonEncode(_oneSession))],
      'PUT /api/marshal/access/default': [
        _ok(_view(defaultVersion: 'v2', defaultAccess: {'createDraft': true})),
        _ok(_view(defaultVersion: 'v3', defaultAccess: {'createDraft': true})),
      ],
    });
    final model = SessionAccessModel(BridgeClient(transport));
    await model.load();

    await pump(tester, SessionsTab(model: model));
    await tester.tap(find.text(_root));
    await tester.pumpAndSettle();

    await tester.tap(choiceIn('Create a draft', 'Off'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save'));
    await tester.pumpAndSettle();

    // Leave the project's page for one of its sessions and come back: the
    // editor is built again from the page, which must hold what the save
    // answered with rather than the value it loaded.
    await tester.tap(find.text('A session'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Back to the project'));
    await tester.pumpAndSettle();

    expect(choiceOf(tester, 'Create a draft'), Choice.on);
    expect(find.text('On, set here'), findsOneWidget);

    await tester.tap(find.text('Save'));
    await tester.pumpAndSettle();

    final puts = transport.requests
        .where((request) => request.path == '/api/marshal/access/default')
        .toList();
    expect(puts, hasLength(2));
    final first = puts.first.body as PutMarshalAccessDefaultRequest;
    final second = puts.last.body as PutMarshalAccessDefaultRequest;
    expect(first.version, 'v1');
    // The second save names the version the first one answered with, so the
    // daemon has nothing to refuse.
    expect(second.version, 'v2');
  });

  testWidgets('an ambiguous session offers its candidate projects', (
    tester,
  ) async {
    final transport = _Scripted({
      'GET /api/projects': [_projects],
      'GET /api/marshal/access': [
        _ok(_view(defaultVersion: 'd-1')),
        _ok(
          _view(
            state: 'ambiguous',
            defaultVersion: 'd-1',
            candidates: ['p-1', 'p-2'],
            selectionVersion: 'sel-1',
          ),
        ),
      ],
      'GET /api/sessions': [_ok(jsonEncode(_oneSession))],
      'PUT /api/marshal/access/selection': [_ok(_view(defaultVersion: 'd-1'))],
    });
    final model = SessionAccessModel(BridgeClient(transport));
    await model.load();

    await pump(tester, SessionsTab(model: model));
    await tester.tap(find.text(_root));
    await tester.pumpAndSettle();
    await tester.tap(find.text('A session'));
    await tester.pumpAndSettle();

    expect(find.text('p-1'), findsOneWidget);
    expect(find.text('p-2'), findsOneWidget);
    await tester.tap(find.text('p-1'));
    await tester.pumpAndSettle();

    final puts = transport.requests
        .where((request) => request.path == '/api/marshal/access/selection')
        .toList();
    expect(puts, hasLength(1));
    final request = puts.single.body;
    expect(request, isA<PutMarshalSelectionRequest>());
    final selection = request as PutMarshalSelectionRequest;
    expect(selection.projectID, 'p-1');
    expect(selection.version, 'sel-1');
  });

  testWidgets('a bridge that is not a daemon offers no editors', (
    tester,
  ) async {
    final transport = _Scripted({
      'GET /api/projects': [_projects],
      'GET /api/marshal/access': [_ok(_view(state: 'unsupported'))],
      'GET /api/sessions': [
        _ok(jsonEncode(const {'sessions': []})),
      ],
    });
    final model = SessionAccessModel(BridgeClient(transport));
    await model.load();

    await pump(tester, SessionsTab(model: model));
    await tester.tap(find.text(_root));
    await tester.pumpAndSettle();

    expect(find.textContaining('This bridge is not a daemon'), findsOneWidget);
    expect(find.text('Save'), findsNothing);
    expect(find.byType(ChoiceRow), findsNothing);
  });
}
