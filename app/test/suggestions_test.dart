import 'dart:async';
import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/suggestions_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/library/suggestions_section.dart';

const _pending = SuggestionEntry(
  id: 1,
  kind: 'fact',
  state: 'pending',
  originalLesson: 'original package wording',
  lesson: 'check the package first',
  revision: 1,
  sources: [
    SuggestionSource(
      sessionID: 'sess-1',
      generation: 'gen-1',
      rationale: 'user asked and test passed',
      citations: [SuggestionCitation(turn: 'Turns 1', accessible: true)],
    ),
  ],
  sourceAvailable: true,
  createdAt: '2026-11-17T03:00:00Z',
  updatedAt: '2026-11-17T03:05:00Z',
);

const _unavailable = SuggestionEntry(
  id: 2,
  kind: 'architecture',
  state: 'pending',
  originalLesson: 'run the tests twice',
  lesson: 'run the tests twice',
  revision: 1,
  sources: [
    SuggestionSource(
      sessionID: 'sess-1',
      generation: 'gen-1',
      rationale: 'user asked and test passed',
      citations: [SuggestionCitation(turn: 'Turns 2', accessible: false)],
    ),
  ],
  sourceAvailable: false,
  createdAt: '2026-11-17T03:00:00Z',
  updatedAt: '2026-11-17T03:05:00Z',
);

const _verifiedSource = SuggestionSource(
  sessionID: 'sess-1',
  generation: 'gen-1',
  rationale: 'user asked and test passed',
  citations: [SuggestionCitation(turn: 'Turns 1', accessible: true)],
  evidenceVerified: true,
);

const _unverifiedSource = SuggestionSource(
  sessionID: 'sess-1',
  generation: 'gen-1',
  rationale: 'legacy rationale that must stay hidden',
  citations: [SuggestionCitation(turn: 'Turns 2', accessible: false)],
);

SuggestionEntry _resolved(
  int id,
  String state, {
  String lesson = 'use the shared cache',
  String? memoryStatus,
  List<SuggestionSource> sources = const [],
}) => SuggestionEntry(
  id: id,
  kind: 'decision',
  state: state,
  originalLesson: lesson,
  lesson: lesson,
  revision: 2,
  memoryID: 9,
  memoryStatus: state == 'approved' ? memoryStatus ?? 'as_approved' : null,
  sources: sources,
  sourceAvailable: true,
  createdAt: '2026-11-17T03:00:00Z',
  updatedAt: '2026-11-17T03:05:00Z',
  resolvedAt: '2026-11-17T03:06:00Z',
);

Future<void> _pump(
  WidgetTester tester,
  SuggestionsSection section, {
  double width = 800,
}) async {
  tester.view.physicalSize = Size(width, 900);
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  await tester.pumpWidget(
    EmberApp(
      brightness: Brightness.light,
      home: SingleChildScrollView(
        padding: const EdgeInsets.all(Space.s20),
        child: section,
      ),
    ),
  );
}

SuggestionsSection _section({
  List<SuggestionEntry> pending = const [_pending],
  List<SuggestionEntry> resolved = const [],
  String? error,
  StateKind? state,
  bool fresh = true,
}) => SuggestionsSection(
  model: SuggestionsModel.fixture(
    pending,
    resolved,
    project: '/home/u/marshal',
    error: error,
    fresh: fresh,
  ),
  state: state,
);

/// A transport that answers canned routes, so a test reads the exact request
/// the model made.
class _Replies implements Transport {
  _Replies(this.replies);

  final Map<String, Response Function()> replies;
  final requests = <Request>[];

  @override
  Future<Response> send(Request request) async {
    requests.add(request);
    final reply = replies['${request.method} ${request.path}'];
    if (reply == null) {
      return Response(
        status: 404,
        body: jsonEncode({'error': 'no canned route'}),
      );
    }
    return reply();
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}

/// A transport whose answers are completed by the test, so late replies can
/// be delivered in a chosen order.
class _Deferred implements Transport {
  final _queues = <String, List<Completer<Response>>>{};
  final requests = <Request>[];

  Completer<Response> expect(String key) {
    final completer = Completer<Response>();
    _queues.putIfAbsent(key, () => []).add(completer);
    return completer;
  }

  @override
  Future<Response> send(Request request) {
    requests.add(request);
    final key = '${request.method} ${request.path}';
    final queue = _queues[key];
    if (queue == null || queue.isEmpty) {
      return Future.value(
        Response(status: 404, body: jsonEncode({'error': 'no canned route'})),
      );
    }
    return queue.removeAt(0).future;
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}

Map<String, Object?> _entryJson({
  int id = 3,
  String state = 'approved',
  String? memoryStatus = 'as_approved',
}) => {
  'id': id,
  'kind': 'decision',
  'state': state,
  'originalLesson': 'use the shared cache',
  'lesson': 'use the shared cache',
  'revision': 2,
  'memoryId': 9,
  'memoryStatus': ?memoryStatus,
  'sourceAvailable': true,
  'createdAt': '2026-11-17T03:00:00Z',
  'updatedAt': '2026-11-17T03:05:00Z',
  'resolvedAt': '2026-11-17T03:06:00Z',
};

String _listBody(List<Map<String, Object?>> resolved) =>
    jsonEncode({'pending': const [], 'resolved': resolved});

void main() {
  testWidgets('a pending suggestion shows its actions and evidence', (
    tester,
  ) async {
    await _pump(tester, _section());
    expect(find.text('Pending'), findsOneWidget);
    expect(find.text('check the package first'), findsOneWidget);
    expect(find.text('original package wording'), findsOneWidget);
    expect(find.text('user asked and test passed'), findsOneWidget);
    expect(find.text('Approve'), findsOneWidget);
    expect(find.text('Edit'), findsOneWidget);
    expect(find.text('Dismiss'), findsOneWidget);
    expect(find.byType(StateMessage), findsNothing);
  });

  testWidgets('an empty section says nothing is waiting', (tester) async {
    await _pump(tester, _section(pending: const []));
    final empty = tester.widgetList<StateMessage>(find.byType(StateMessage));
    expect(empty.map((m) => m.kind), contains(StateKind.empty));
  });

  testWidgets('an approved suggestion offers undo', (tester) async {
    await _pump(
      tester,
      _section(pending: const [], resolved: [_resolved(3, 'approved')]),
    );
    expect(find.text('Resolved'), findsOneWidget);
    expect(find.text('use the shared cache'), findsOneWidget);
    expect(find.text('approved · decision'), findsOneWidget);
    expect(find.text('In memory as approved'), findsOneWidget);
    expect(find.text('Undo'), findsOneWidget);
  });

  testWidgets('a dismissed suggestion is readable history', (tester) async {
    await _pump(
      tester,
      _section(pending: const [], resolved: [_resolved(4, 'dismissed')]),
    );
    expect(find.text('use the shared cache'), findsOneWidget);
    expect(find.text('dismissed · decision'), findsOneWidget);
    expect(find.text('Undo'), findsNothing);
  });

  testWidgets('a covered suggestion is readable history', (tester) async {
    await _pump(
      tester,
      _section(pending: const [], resolved: [_resolved(5, 'covered')]),
    );
    expect(find.text('use the shared cache'), findsOneWidget);
    expect(find.text('covered · decision'), findsOneWidget);
    expect(find.text('Undo'), findsNothing);
  });

  testWidgets('an undone suggestion is readable history', (tester) async {
    await _pump(
      tester,
      _section(pending: const [], resolved: [_resolved(6, 'undone')]),
    );
    expect(find.text('use the shared cache'), findsOneWidget);
    expect(find.text('undone · decision'), findsOneWidget);
    expect(find.text('Undo'), findsNothing);
  });

  testWidgets('an unavailable source disables approval', (tester) async {
    await _pump(tester, _section(pending: const [_unavailable]));
    expect(find.text('source unavailable'), findsWidgets);
    final approve = tester.widget<Btn>(find.widgetWithText(Btn, 'Approve'));
    expect(approve.onTap, isNull);
    final dismiss = tester.widget<Btn>(find.widgetWithText(Btn, 'Dismiss'));
    expect(dismiss.onTap, isNotNull);
  });

  testWidgets('a read failure shows the error state', (tester) async {
    await _pump(
      tester,
      _section(
        pending: const [],
        resolved: const [],
        error: 'The daemon has no database for this project.',
      ),
    );
    final error = tester.widgetList<StateMessage>(find.byType(StateMessage));
    expect(error.map((m) => m.kind), contains(StateKind.error));
    expect(
      find.text('The daemon has no database for this project.'),
      findsOneWidget,
    );
  });

  for (final width in [390.0, 1440.0]) {
    testWidgets('resolved decisions and linked memory are distinct at $width', (
      tester,
    ) async {
      final resolved = [
        _resolved(3, 'approved', lesson: 'approved as applied'),
        _resolved(
          4,
          'approved',
          lesson: 'approved changed',
          memoryStatus: 'changed',
        ),
        _resolved(
          5,
          'approved',
          lesson: 'approved missing',
          memoryStatus: 'missing',
        ),
        _resolved(
          6,
          'approved',
          lesson: 'approved unverified',
          memoryStatus: 'unverified',
        ),
        _resolved(7, 'covered', lesson: 'covered lesson'),
        _resolved(8, 'dismissed', lesson: 'dismissed lesson'),
        _resolved(9, 'undone', lesson: 'undone lesson'),
      ];
      await _pump(
        tester,
        _section(pending: const [], resolved: resolved),
        width: width,
      );
      expect(find.text('In memory as approved'), findsOneWidget);
      expect(find.text('Changed since approval'), findsOneWidget);
      expect(find.text('No longer in project memory'), findsOneWidget);
      expect(find.text("Couldn't verify"), findsOneWidget);
      // Only the unchanged, freshly verified approval offers Undo.
      expect(find.text('Undo'), findsOneWidget);

      await tester.tap(find.text('approved as applied'));
      await tester.pumpAndSettle();
      expect(find.text('Approved'), findsOneWidget);
      expect(find.text('Original lesson'), findsOneWidget);
      expect(find.text('Reviewed lesson'), findsOneWidget);
      expect(find.text('Project memory'), findsOneWidget);
      expect(find.text('In memory as approved'), findsWidgets);
    });
  }

  for (final width in [390.0, 1440.0]) {
    testWidgets(
      'stale claims and unavailable rationale never render at $width',
      (tester) async {
        await _pump(
          tester,
          _section(
            pending: const [],
            resolved: [_resolved(3, 'approved', lesson: 'stale approval')],
            fresh: false,
          ),
          width: width,
        );
        expect(find.text('In memory as approved'), findsNothing);
        expect(find.text('Memory status not verified'), findsOneWidget);
        expect(find.text('Undo'), findsNothing);
        expect(find.byType(StateMessage), findsOneWidget);

        await _pump(
          tester,
          _section(
            pending: const [],
            resolved: [
              _resolved(
                4,
                'dismissed',
                lesson: 'missing source lesson',
                sources: const [_unverifiedSource],
              ),
            ],
          ),
          width: width,
        );
        await tester.tap(find.text('missing source lesson'));
        await tester.pumpAndSettle();
        expect(find.text('Source unavailable'), findsWidgets);
        expect(
          find.text('legacy rationale that must stay hidden'),
          findsNothing,
        );
        expect(
          find.text(
            'Rationale unavailable until every cited turn is verified.',
          ),
          findsOneWidget,
        );
      },
    );
  }

  testWidgets('a verified resolved source shows its rationale and cites', (
    tester,
  ) async {
    await _pump(
      tester,
      _section(
        pending: const [],
        resolved: [
          _resolved(
            3,
            'approved',
            lesson: 'verified approval',
            sources: const [_verifiedSource],
          ),
        ],
      ),
    );
    await tester.tap(find.text('verified approval'));
    await tester.pumpAndSettle();
    expect(find.text('user asked and test passed'), findsOneWidget);
    expect(find.text('Open Turns 1'), findsOneWidget);
  });

  test('undo refusal refreshes without implying success', () async {
    var listCalls = 0;
    final transport = _Replies({
      'GET /api/library/suggestions': () {
        listCalls++;
        return Response(
          status: 200,
          body: _listBody([
            _entryJson(memoryStatus: listCalls == 1 ? 'as_approved' : null),
          ]),
        );
      },
      'POST /api/library/suggestions/3/undo': () => Response(
        status: 409,
        body: jsonEncode({
          'error': 'undo is unsafe: the memory changed since approval',
        }),
      ),
    });
    final model = SuggestionsModel(
      client: BridgeClient(transport),
      project: '/home/u/marshal',
    );
    addTearDown(model.dispose);
    await model.load();
    expect(model.fresh, isTrue);
    expect(model.resolved.single.memoryStatus, 'as_approved');

    await model.undo(model.resolved.single);
    expect(listCalls, 2);
    expect(model.busy, isFalse);
    expect(model.fresh, isTrue);
    expect(model.error, contains('undo is unsafe'));
    expect(model.resolved.single.state, 'approved');
    expect(model.resolved.single.memoryStatus, isNull);
  });

  test('late citations and stale claims never render', () async {
    final transport = _Deferred();
    final model = SuggestionsModel(
      client: BridgeClient(transport),
      project: '/home/u/marshal',
    );
    addTearDown(model.dispose);

    final initial = transport.expect('GET /api/library/suggestions');
    final loading = model.load();
    initial.complete(Response(status: 200, body: _listBody([_entryJson()])));
    await loading;
    expect(model.fresh, isTrue);
    expect(model.resolved, hasLength(1));

    // A superseded citation reply lands nowhere.
    final first = transport.expect('GET /api/library/suggestions/3/evidence');
    final second = transport.expect('GET /api/library/suggestions/3/evidence');
    final openFirst = model.openCitation(3, 0, 0);
    expect(model.evidenceLoading, isTrue);
    final openSecond = model.openCitation(3, 0, 1);
    second.complete(
      Response(
        status: 200,
        body: jsonEncode({'available': true, 'role': 'user', 'text': 'second'}),
      ),
    );
    await openSecond;
    expect(model.evidence?.text, 'second');
    expect(model.evidenceLoading, isFalse);
    first.complete(
      Response(
        status: 200,
        body: jsonEncode({'available': true, 'role': 'user', 'text': 'first'}),
      ),
    );
    await openFirst;
    expect(model.evidence?.text, 'second');

    // Closing the citation drops its text and invalidates pending reads.
    final closing = transport.expect('GET /api/library/suggestions/3/evidence');
    final openClosing = model.openCitation(3, 0, 0);
    model.closeCitation();
    expect(model.evidence, isNull);
    closing.complete(
      Response(
        status: 200,
        body: jsonEncode({'available': true, 'text': 'late'}),
      ),
    );
    await openClosing;
    expect(model.evidence, isNull);

    // A late list reply from before a scope change is discarded.
    final beforeScope = transport.expect('GET /api/library/suggestions');
    final staleLoad = model.load();
    model.invalidate(clearDecisions: true);
    expect(model.resolved, isEmpty);
    expect(model.fresh, isFalse);
    beforeScope.complete(
      Response(status: 200, body: _listBody([_entryJson()])),
    );
    await staleLoad;
    expect(model.resolved, isEmpty);
    expect(model.fresh, isFalse);

    // A recoverable failure keeps decisions but withdraws freshness.
    final recover = transport.expect('GET /api/library/suggestions');
    final reload = model.load();
    recover.complete(Response(status: 200, body: _listBody([_entryJson()])));
    await reload;
    expect(model.resolved, hasLength(1));
    model.invalidate(clearDecisions: false);
    expect(model.resolved, hasLength(1));
    expect(model.fresh, isFalse);
  });

  test('authorization failure clears all content', () async {
    final transport = _Replies({
      'GET /api/library/suggestions': () =>
          Response(status: 401, body: jsonEncode({'error': 'signed out'})),
    });
    final model = SuggestionsModel(
      client: BridgeClient(transport),
      project: '/home/u/marshal',
    );
    addTearDown(model.dispose);
    await model.load();
    expect(model.resolved, isEmpty);
    expect(model.pending, isEmpty);
    expect(model.loaded, isFalse);
    expect(model.fresh, isFalse);
    expect(model.error, contains('signed out'));
  });
}
