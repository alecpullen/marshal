import 'dart:async';
import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart'
    show BridgeClient, ProjectSettingsVersion;
import 'package:marshal_app/src/client/contract.g.dart' as contract;
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/project_model.dart';
import 'package:marshal_app/src/model/project_recall_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/project/project_page.dart';
import 'package:marshal_app/src/ui/project/project_recall_view.dart';

/// The moment the fixtures are measured against.
final _now = DateTime.utc(2026, 12, 21, 10);

/// A transport a test scripts per request: it records each request and lets
/// the handler answer, throw or leave a future pending.
class _RecallTransport implements Transport {
  _RecallTransport(this.handler);

  Future<Response> Function(Request request) handler;
  final List<Request> requests = [];

  @override
  Future<Response> send(Request request) {
    requests.add(request);
    return handler(request);
  }

  @override
  Stream<String> lines(Request request) =>
      throw StateError('project recall opens no stream');
}

Response _json(Map<String, Object?> body, {int status = 200}) => Response(
  status: status,
  headers: const {'content-type': 'application/json'},
  body: jsonEncode(body),
);

BridgeFailure _failure(int status, String code, String message) =>
    BridgeFailure(status, message, code: code);

RecallRef _ref(
  int turnSeq, {
  String session = 's-1',
  bool live = false,
  String? title = 'Daemon reconnect decision',
}) => RecallRef(
  sessionID: session,
  generationID: live ? null : 'g-1',
  generationSeq: live ? null : 2,
  turnSeq: turnSeq,
  messageID: live ? turnSeq : null,
  role: 'user',
  createdAt: '2026-12-21T10:00:00Z',
  live: live,
  title: title,
);

Map<String, dynamic> _body(Request request) =>
    request.body as Map<String, dynamic>;

Map<String, Object?> _hitJson(RecallRef ref, String match) => {
  'ref': ref.toJson(),
  'snippet': {'before': 'we ', 'match': match, 'after': ' again'},
  'score': 1,
};

Map<String, Object?> _contextJson(
  RecallRef ref, {
  List<RecallTurn>? turns,
  bool moreBefore = false,
  bool moreAfter = false,
}) => {
  'ref': ref.toJson(),
  if (turns != null)
    'turns': [
      for (final turn in turns)
        {
          'ref': turn.ref.toJson(),
          'content': turn.content,
          if (turn.matched == true) 'matched': true,
        },
    ],
  if (moreBefore) 'moreBefore': true,
  if (moreAfter) 'moreAfter': true,
};

Future<void> _pump(
  WidgetTester tester,
  ProjectRecallModel model, {
  String hostLabel = 'local',
  String projectLabel = 'alpha',
  DateTime? now,
}) async {
  await tester.pumpWidget(
    EmberApp(
      brightness: Brightness.light,
      home: ProjectRecallView(
        model: model,
        hostLabel: hostLabel,
        projectLabel: projectLabel,
        now: now ?? _now,
      ),
    ),
  );
}

Future<void> _submit(WidgetTester tester, String phrase) async {
  await tester.enterText(find.byType(EditableText), phrase);
  await tester.pump();
  tester.widget<EditableText>(find.byType(EditableText)).onSubmitted!(phrase);
  await tester.pump();
  await tester.pump();
}

void main() {
  testWidgets('project Recall opens without a thread', (tester) async {
    final transport = _RecallTransport((request) async {
      if (request.path == '/api/projects/recall') {
        return _json({
          'hits': [_hitJson(_ref(3), 'daemon reconnect')],
          'total': 1,
        });
      }
      throw StateError('unexpected path ${request.path}');
    });
    ProjectModel projectModel() => ProjectModel(
      root: '/home/u/alpha',
      name: 'alpha',
      now: () => _now,
      read: () async => ProjectSettingsVersion(
        settings: contract.ProjectSettings.fromJson(const {'mode': 'act'}),
        etag: 'v1',
      ),
      write: (next, etag) async =>
          ProjectSettingsVersion(settings: next, etag: 'v2'),
      readHealth: () async => contract.ProjectHealth.fromJson(const {
        'trust': 'trusted',
        'gateRunnable': 'yes',
        'mirrorFresh': <Object?>[],
        'orphanWorktrees': <Object?>[],
      }),
      readRuns: () async => const <contract.RunListEntry>[],
    );
    tester.view.physicalSize = const Size(1440, 1600);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: ProjectPage(
          model: projectModel(),
          hostLabel: 'box',
          now: _now,
          recallFor: (host, root) => ProjectRecallModel(
            client: BridgeClient(transport),
            project: root,
          ),
        ),
      ),
    );
    await tester.pump();
    await tester.tap(find.text('Search past work'));
    await tester.pumpAndSettle();
    expect(find.textContaining('alpha · box'), findsWidgets);
    expect(find.text('Search history'), findsOneWidget);
    await _submit(tester, 'daemon reconnect');
    expect(find.textContaining('we daemon reconnect'), findsOneWidget);
    expect(find.textContaining('Daemon reconnect decision'), findsOneWidget);
    expect(find.textContaining('s-1'), findsNothing);
    // The search went to the project route only: no session was opened.
    expect(transport.requests, isNotEmpty);
    for (final request in transport.requests) {
      expect(request.path, '/api/projects/recall');
    }
    expect(
      transport.requests.every((r) => !r.path.startsWith('/api/sessions')),
      isTrue,
    );
  });

  testWidgets('partial zero hits are not empty', (tester) async {
    final transport = _RecallTransport(
      (request) async => _json({
        'hits': <Object?>[],
        'unavailable': ['live'],
        'total': 0,
      }),
    );
    final model = ProjectRecallModel(
      client: BridgeClient(transport),
      project: '/home/u/alpha',
    );
    await _pump(tester, model);
    await _submit(tester, 'phrase');
    expect(model.completeEmpty, isFalse);
    expect(
      find.textContaining('Partial results — unavailable: live transcripts'),
      findsOneWidget,
    );
    expect(find.textContaining('No matches'), findsNothing);
  });

  testWidgets('failed page preserves prior hits', (tester) async {
    var calls = 0;
    final transport = _RecallTransport((request) async {
      calls++;
      if (calls == 1) {
        return _json({
          'hits': [_hitJson(_ref(3), 'first match')],
          'nextCursor': 'cursor-1',
          'total': 2,
        });
      }
      if (calls == 2) {
        throw _failure(502, 'retryable', 'the bridge could not read history');
      }
      return _json({
        'hits': [_hitJson(_ref(7), 'second match')],
        'total': 2,
      });
    });
    final model = ProjectRecallModel(
      client: BridgeClient(transport),
      project: '/home/u/alpha',
    );
    await _pump(tester, model);
    await _submit(tester, 'phrase');
    expect(find.textContaining('we first match'), findsOneWidget);
    await tester.tap(find.text('Load more results'));
    await tester.pump();
    await tester.pump();
    expect(model.pageFailure, isNotNull);
    expect(model.hits, hasLength(1));
    expect(model.nextCursor, 'cursor-1');
    expect(find.textContaining('we first match'), findsOneWidget);
    expect(find.textContaining('could not read history'), findsOneWidget);
    // Retrying the same page appends to the earlier page.
    await tester.tap(find.text('Try again'));
    await tester.pump();
    await tester.pump();
    expect(model.pageFailure, isNull);
    expect(model.hits, hasLength(2));
    expect(find.textContaining('we second match'), findsOneWidget);
    final paged = _body(transport.requests[1]);
    expect(paged['cursor'], 'cursor-1');
    expect(paged['query'], 'phrase');
    expect(paged['project'], '/home/u/alpha');
  });

  test('stale replies never restore snippets', () async {
    // A new query supersedes the previous search's in-flight reply.
    final first = Completer<Response>();
    final second = Completer<Response>();
    var call = 0;
    final transport = _RecallTransport((request) {
      call++;
      return call == 1 ? first.future : second.future;
    });
    final model = ProjectRecallModel(
      client: BridgeClient(transport),
      project: '/home/u/alpha',
    );
    final pendingFirst = model.search('first phrase');
    final pendingSecond = model.search('second phrase');
    second.complete(
      _json({
        'hits': [_hitJson(_ref(7), 'second match')],
        'total': 1,
      }),
    );
    await pendingSecond;
    expect(model.hits.single.snippet.match, 'second match');
    first.complete(
      _json({
        'hits': [_hitJson(_ref(3), 'first match')],
        'total': 1,
      }),
    );
    await pendingFirst;
    expect(model.hits.single.snippet.match, 'second match');

    // A closed detail's reply does not reopen it.
    final detail = Completer<Response>();
    final detailTransport = _RecallTransport((request) {
      if (request.path == '/api/projects/recall') {
        return Future.value(
          _json({
            'hits': [_hitJson(_ref(3), 'phrase')],
            'total': 1,
          }),
        );
      }
      return detail.future;
    });
    final opened = ProjectRecallModel(
      client: BridgeClient(detailTransport),
      project: '/home/u/alpha',
    );
    await opened.search('phrase');
    final inspecting = opened.inspect(_ref(3));
    opened.closeDetail();
    detail.complete(
      _json(
        _contextJson(
          _ref(3),
          turns: [RecallTurn(ref: _ref(3), content: 'secret', matched: true)],
        ),
      ),
    );
    await inspecting;
    expect(opened.detail, isNull);

    // A disconnect clears the text and discards pending replies, keeping only
    // the submitted phrase.
    final late = Completer<Response>();
    final lateTransport = _RecallTransport((request) {
      if (request.path == '/api/projects/recall/context') return late.future;
      return Future.value(
        _json({
          'hits': [_hitJson(_ref(3), 'phrase')],
          'total': 1,
        }),
      );
    });
    final cut = ProjectRecallModel(
      client: BridgeClient(lateTransport),
      project: '/home/u/alpha',
    );
    await cut.search('phrase');
    final lateInspect = cut.inspect(_ref(3));
    cut.disconnect();
    expect(cut.hits, isEmpty);
    expect(cut.submitted, 'phrase');
    expect(cut.disconnected, isTrue);
    late.complete(
      _json(
        _contextJson(
          _ref(3),
          turns: [
            RecallTurn(ref: _ref(3), content: 'late text', matched: true),
          ],
        ),
      ),
    );
    await lateInspect;
    expect(cut.detail, isNull);
    expect(cut.hits, isEmpty);

    // Disposing the old scope's model discards its pending reply; the new
    // scope starts empty.
    final oldReply = Completer<Response>();
    final oldTransport = _RecallTransport((request) => oldReply.future);
    final oldScope = ProjectRecallModel(
      client: BridgeClient(oldTransport),
      project: '/home/u/alpha',
    );
    final oldSearch = oldScope.search('phrase');
    oldScope.dispose();
    final newScope = ProjectRecallModel(
      client: BridgeClient(
        _RecallTransport(
          (request) async => _json({
            'hits': [_hitJson(_ref(9), 'new scope')],
            'total': 1,
          }),
        ),
      ),
      project: '/home/u/beta',
    );
    await newScope.search('phrase');
    oldReply.complete(
      _json({
        'hits': [_hitJson(_ref(3), 'old scope')],
        'total': 1,
      }),
    );
    await oldSearch;
    expect(oldScope.hits, isEmpty);
    expect(newScope.hits.single.snippet.match, 'new scope');
  });

  testWidgets('source unavailable clears only the affected snippet', (
    tester,
  ) async {
    final transport = _RecallTransport((request) async {
      if (request.path == '/api/projects/recall') {
        return _json({
          'hits': [
            _hitJson(_ref(3), 'gone match'),
            _hitJson(_ref(7), 'kept match'),
          ],
          'total': 2,
        });
      }
      throw _failure(404, 'source_unavailable', 'source unavailable');
    });
    final model = ProjectRecallModel(
      client: BridgeClient(transport),
      project: '/home/u/alpha',
    );
    await _pump(tester, model);
    await _submit(tester, 'phrase');
    expect(find.textContaining('we gone match'), findsOneWidget);
    await tester.tap(find.text('Open').first);
    await tester.pump();
    await tester.pump();
    expect(model.sourceUnavailable, isTrue);
    expect(model.detail, isNull);
    expect(model.hits, hasLength(1));
    expect(find.textContaining('we gone match'), findsNothing);
    expect(find.textContaining('we kept match'), findsOneWidget);
    expect(find.textContaining('Source unavailable'), findsOneWidget);
    expect(find.textContaining('This turn is not available'), findsOneWidget);
  });

  testWidgets('uncoded 404 is unavailable capability, not a vanished source', (
    tester,
  ) async {
    final model = ProjectRecallModel(
      client: BridgeClient(
        _RecallTransport(
          (request) async => _json({'error': 'not a daemon'}, status: 404),
        ),
      ),
      project: '/home/u/alpha',
    );
    await _pump(tester, model);
    await _submit(tester, 'phrase');
    expect(model.featureUnavailable, isTrue);
    expect(model.sourceUnavailable, isFalse);
    expect(
      find.textContaining('Project Recall is not available'),
      findsOneWidget,
    );
  });

  testWidgets('whitespace submission makes no request', (tester) async {
    final transport = _RecallTransport(
      (request) async => _json({'hits': <Object?>[], 'total': 0}),
    );
    final model = ProjectRecallModel(
      client: BridgeClient(transport),
      project: '/home/u/alpha',
    );
    await _pump(tester, model);
    await _submit(tester, '   ');
    await tester.pump();
    expect(transport.requests, isEmpty);
    expect(model.submitted, '');
  });

  testWidgets('complete empty search shows no matches', (tester) async {
    final model = ProjectRecallModel(
      client: BridgeClient(
        _RecallTransport(
          (request) async => _json({
            'hits': <Object?>[],
            'unavailable': <String>[],
            'total': 0,
          }),
        ),
      ),
      project: '/home/u/alpha',
    );
    await _pump(tester, model);
    await _submit(tester, 'phrase');
    expect(model.completeEmpty, isTrue);
    expect(
      find.textContaining(
        "No matches in this project's live transcripts and archived generations",
      ),
      findsOneWidget,
    );
  });

  testWidgets('live hit metadata names its conversation', (tester) async {
    final model = ProjectRecallModel(
      client: BridgeClient(
        _RecallTransport(
          (request) async => _json({
            'hits': [_hitJson(_ref(3, live: true), 'live match')],
            'total': 1,
          }),
        ),
      ),
      project: '/home/u/alpha',
    );
    await _pump(tester, model);
    await _submit(tester, 'phrase');
    expect(find.text('Daemon reconnect decision'), findsOneWidget);
    expect(find.text(' · You · now'), findsOneWidget);
    expect(find.textContaining('live turn'), findsNothing);
    expect(find.textContaining('s-1'), findsNothing);
  });

  testWidgets('a result is named by its conversation', (tester) async {
    final model = ProjectRecallModel(
      client: BridgeClient(
        _RecallTransport(
          (request) async => _json({
            'hits': [_hitJson(_ref(3), 'match')],
            'total': 1,
          }),
        ),
      ),
      project: '/home/u/alpha',
    );
    await _pump(tester, model);
    await _submit(tester, 'phrase');
    expect(find.text('Daemon reconnect decision'), findsOneWidget);
    expect(find.text(' · You · now'), findsOneWidget);
  });

  testWidgets('an untitled one says so', (tester) async {
    final model = ProjectRecallModel(
      client: BridgeClient(
        _RecallTransport(
          (request) async => _json({
            'hits': [_hitJson(_ref(3, title: null), 'match')],
            'total': 1,
          }),
        ),
      ),
      project: '/home/u/alpha',
    );
    await _pump(tester, model);
    await _submit(tester, 'phrase');
    expect(find.text('Untitled conversation'), findsOneWidget);
    expect(find.text(' · You · now'), findsOneWidget);
  });

  testWidgets('no id is shown', (tester) async {
    final transport = _RecallTransport((request) async {
      if (request.path == '/api/projects/recall') {
        return _json({
          'hits': [_hitJson(_ref(3), 'phrase')],
          'total': 1,
        });
      }
      return _json(
        _contextJson(
          _ref(3),
          turns: [RecallTurn(ref: _ref(3), content: 'phrase', matched: true)],
        ),
      );
    });
    final model = ProjectRecallModel(
      client: BridgeClient(transport),
      project: '/home/u/alpha',
    );
    await _pump(tester, model);
    await _submit(tester, 'phrase');
    await tester.tap(find.text('Open'));
    await tester.pump();
    await tester.pump();
    for (final text in tester.widgetList<Text>(find.byType(Text))) {
      final drawn = text.data ?? text.textSpan?.toPlainText() ?? '';
      expect(drawn, isNot(contains('s-1')));
    }
    for (final tip in tester.widgetList<Tip>(find.byType(Tip))) {
      expect(tip.message, isNot(contains('s-1')));
    }
  });

  testWidgets('detail and expansion use the exact edge', (tester) async {
    final contextRequests = <Request>[];
    final transport = _RecallTransport((request) async {
      if (request.path == '/api/projects/recall') {
        return _json({
          'hits': [_hitJson(_ref(3), 'phrase')],
          'total': 1,
        });
      }
      contextRequests.add(request);
      final body = request.body as Map<String, dynamic>;
      if (body['loadMore'] == 'after') {
        return _json(
          _contextJson(
            _ref(3),
            turns: [
              RecallTurn(ref: _ref(5), content: 'next after'),
              RecallTurn(ref: _ref(6), content: 'later after'),
            ],
            moreBefore: true,
            moreAfter: true,
          ),
        );
      }
      if (body['loadMore'] == 'before') {
        return _json(
          _contextJson(
            _ref(3),
            turns: [RecallTurn(ref: _ref(1), content: 'earlier before')],
            moreBefore: true,
            moreAfter: true,
          ),
        );
      }
      return _json(
        _contextJson(
          _ref(3),
          turns: [
            RecallTurn(ref: _ref(2), content: 'before phrase'),
            RecallTurn(ref: _ref(3), content: 'phrase', matched: true),
            RecallTurn(ref: _ref(4), content: 'after phrase'),
          ],
          moreBefore: true,
          moreAfter: true,
        ),
      );
    });
    final model = ProjectRecallModel(
      client: BridgeClient(transport),
      project: '/home/u/alpha',
    );
    await _pump(tester, model);
    await _submit(tester, 'phrase');
    await tester.tap(find.text('Open'));
    await tester.pump();
    await tester.pump();
    expect(find.textContaining('phrase'), findsWidgets);
    expect(find.textContaining('before phrase'), findsOneWidget);
    expect(find.textContaining('after phrase'), findsOneWidget);
    // Expanding with no detail makes no request; here there is detail.
    await tester.tap(find.text('Load later turns'));
    await tester.pump();
    await tester.pump();
    expect(contextRequests, hasLength(2));
    final afterBody = _body(contextRequests[1]);
    final expandedRef = afterBody['ref'] as RecallRef;
    final expandedEdge = afterBody['edge'] as RecallRef;
    expect(expandedRef.turnSeq, 3);
    expect(expandedEdge.turnSeq, 4);
    expect(afterBody['loadMore'], 'after');
    expect(model.detail!.turns, hasLength(5));
    await tester.tap(find.text('Load earlier turns'));
    await tester.pump();
    await tester.pump();
    final beforeBody = _body(contextRequests[2]);
    final beforeEdge = beforeBody['edge'] as RecallRef;
    expect(beforeEdge.turnSeq, 2);
    expect(beforeBody['loadMore'], 'before');
    expect(model.detail!.turns!.first.content, 'earlier before');
    // Returning to results keeps the query and its hits.
    await tester.tap(find.text('Back to results'));
    await tester.pump();
    expect(model.detail, isNull);
    expect(model.submitted, 'phrase');
    expect(model.hits, hasLength(1));
    expect(find.textContaining('we phrase'), findsOneWidget);
  });

  testWidgets('failed search retries and disconnect keeps only the phrase', (
    tester,
  ) async {
    var fail = true;
    final transport = _RecallTransport((request) async {
      if (fail) throw const BridgeUnreachable();
      return _json({
        'hits': [_hitJson(_ref(3), 'recovered match')],
        'total': 1,
      });
    });
    final model = ProjectRecallModel(
      client: BridgeClient(transport),
      project: '/home/u/alpha',
    );
    await _pump(tester, model);
    await _submit(tester, 'phrase');
    expect(model.disconnected, isTrue);
    expect(model.hits, isEmpty);
    expect(model.submitted, 'phrase');
    expect(find.textContaining('The connection to local'), findsOneWidget);
    expect(find.textContaining('Disconnected.'), findsOneWidget);
    fail = false;
    await tester.tap(find.text('Try again'));
    await tester.pump();
    await tester.pump();
    expect(model.disconnected, isFalse);
    expect(model.hits, hasLength(1));
    expect(find.textContaining('we recovered match'), findsOneWidget);
    // Retry ran a fresh search from page one.
    final retried = _body(transport.requests.last);
    expect(retried['query'], 'phrase');
    expect(retried.containsKey('cursor'), isFalse);
  });

  testWidgets('access denial and unavailable capability clear the view', (
    tester,
  ) async {
    final denied = ProjectRecallModel(
      client: BridgeClient(
        _RecallTransport(
          (request) async =>
              throw _failure(403, 'access_denied', 'access denied'),
        ),
      ),
      project: '/home/u/alpha',
    );
    await _pump(tester, denied);
    await _submit(tester, 'phrase');
    expect(denied.accessDenied, isTrue);
    expect(denied.submitted, '');
    expect(denied.hits, isEmpty);
    expect(find.textContaining('Access denied'), findsOneWidget);

    final unavailable = ProjectRecallModel(
      client: BridgeClient(
        _RecallTransport(
          (request) async => throw _failure(501, 'unavailable', 'unavailable'),
        ),
      ),
      project: '/home/u/alpha',
    );
    await _pump(tester, unavailable);
    await _submit(tester, 'phrase');
    expect(unavailable.featureUnavailable, isTrue);
    expect(
      find.textContaining('Project Recall is not available'),
      findsOneWidget,
    );
    expect(
      find.textContaining(
        'Not available on local: this host does not support searching past '
        'work.',
      ),
      findsOneWidget,
    );

    final retryable = ProjectRecallModel(
      client: BridgeClient(
        _RecallTransport(
          (request) async =>
              throw _failure(502, 'retryable', 'upstream failed'),
        ),
      ),
      project: '/home/u/alpha',
    );
    await _pump(tester, retryable);
    await _submit(tester, 'phrase');
    expect(retryable.searchFailure, isNotNull);
    expect(find.textContaining('upstream failed'), findsOneWidget);
    expect(find.text('Try again'), findsOneWidget);
  });

  testWidgets('retryable detail failure keeps the hit and retries', (
    tester,
  ) async {
    var failDetail = true;
    final transport = _RecallTransport((request) async {
      if (request.path == '/api/projects/recall') {
        return _json({
          'hits': [_hitJson(_ref(3), 'phrase')],
          'total': 1,
        });
      }
      if (failDetail) throw _failure(502, 'retryable', 'upstream failed');
      return _json(
        _contextJson(
          _ref(3),
          turns: [RecallTurn(ref: _ref(3), content: 'phrase', matched: true)],
          moreBefore: true,
        ),
      );
    });
    final model = ProjectRecallModel(
      client: BridgeClient(transport),
      project: '/home/u/alpha',
    );
    await _pump(tester, model);
    await _submit(tester, 'phrase');
    await tester.tap(find.text('Open'));
    await tester.pump();
    await tester.pump();
    expect(model.detailFailure, isNotNull);
    expect(model.sourceUnavailable, isFalse);
    expect(model.hits, hasLength(1));
    expect(find.textContaining('upstream failed'), findsOneWidget);
    failDetail = false;
    await tester.tap(find.text('Try again'));
    await tester.pump();
    await tester.pump();
    expect(model.detailFailure, isNull);
    expect(model.detail, isNotNull);
    expect(find.textContaining('phrase'), findsWidgets);
  });

  testWidgets('retryable expansion failure keeps the detail and retries', (
    tester,
  ) async {
    var failEdge = true;
    final transport = _RecallTransport((request) async {
      if (request.path == '/api/projects/recall') {
        return _json({
          'hits': [_hitJson(_ref(3), 'phrase')],
          'total': 1,
        });
      }
      final body = request.body as Map<String, dynamic>;
      if (body['loadMore'] == 'after') {
        if (failEdge) throw _failure(502, 'retryable', 'edge failed');
        return _json(
          _contextJson(
            _ref(3),
            turns: [RecallTurn(ref: _ref(4), content: 'next after')],
            moreBefore: true,
          ),
        );
      }
      return _json(
        _contextJson(
          _ref(3),
          turns: [RecallTurn(ref: _ref(3), content: 'phrase', matched: true)],
          moreAfter: true,
        ),
      );
    });
    final model = ProjectRecallModel(
      client: BridgeClient(transport),
      project: '/home/u/alpha',
    );
    await _pump(tester, model);
    await _submit(tester, 'phrase');
    await tester.tap(find.text('Open'));
    await tester.pump();
    await tester.pump();
    await tester.tap(find.text('Load later turns'));
    await tester.pump();
    await tester.pump();
    expect(model.detailFailure, isNotNull);
    expect(model.detail, isNotNull);
    expect(model.hits, hasLength(1));
    expect(find.textContaining('edge failed'), findsOneWidget);
    failEdge = false;
    await tester.tap(find.text('Try again'));
    await tester.pump();
    await tester.pump();
    expect(model.detailFailure, isNull);
    expect(model.detail!.turns, hasLength(2));
    expect(model.detail!.turns!.last.content, 'next after');
  });

  test('expand without detail makes no request', () async {
    final transport = _RecallTransport((request) async {
      return _json({
        'hits': [_hitJson(_ref(3), 'phrase')],
        'total': 1,
      });
    });
    final model = ProjectRecallModel(
      client: BridgeClient(transport),
      project: '/home/u/alpha',
    );
    await model.search('phrase');
    final before = transport.requests.length;
    await model.expand('after');
    expect(transport.requests.length, before);
    await model.retry();
    expect(transport.requests.length, before + 1);
    expect(_body(transport.requests.last)['query'], 'phrase');
  });
}
