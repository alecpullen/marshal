import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/recall_model.dart';
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/thread/thread_screen.dart';

import 'support.dart';

/// The thread's Recall action (ML-05): Quote to draft composes the server's
/// quoted text into the unsent draft, keeping the existing text; a refused
/// quote leaves the draft unchanged; a busy thread still searches and inspects,
/// and quoting touches only the unsent composer.
RecallRef _ref(int turnSeq) => RecallRef(
  sessionID: 's-1',
  generationID: 'g-1',
  generationSeq: 2,
  turnSeq: turnSeq,
  role: 'user',
  createdAt: '2026-12-21T10:00:00Z',
  title: 'Daemon reconnect decision',
);

RecallHit _hit(int turnSeq, String match) => RecallHit(
  ref: _ref(turnSeq),
  snippet: RecallSnippet(before: 'we ', match: match, after: ' again'),
  score: 1,
);

RecallSource _source({
  Future<RecallResponse> Function(String, String?)? search,
  Future<RecallContextResponse> Function(RecallRef, String?)? inspect,
  Future<RecallQuoteResponse> Function(List<RecallRef>, String)? quote,
}) => RecallSource(
  search:
      search ??
      (query, cursor) async =>
          RecallResponse(hits: [_hit(3, 'daemon reconnect')], total: 1),
  inspect:
      inspect ??
      (ref, loadMore) async => RecallContextResponse(
        ref: ref,
        turns: [
          RecallTurn(ref: _ref(3), content: 'the matching turn', matched: true),
        ],
      ),
  quote:
      quote ??
      (refs, existing) async =>
          RecallQuoteResponse(text: '$existing\n\n[quote]'),
);

Future<void> _pumpThread(
  WidgetTester tester, {
  required RecallSource source,
  required ThreadViewState view,
}) async {
  tester.view.physicalSize = const Size(900, 700);
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  tester.platformDispatcher.accessibilityFeaturesTestValue =
      const FakeAccessibilityFeatures(disableAnimations: true);
  addTearDown(tester.platformDispatcher.clearAccessibilityFeaturesTestValue);
  await tester.pumpWidget(
    EmberApp(
      brightness: Brightness.light,
      home: ThreadScreen(
        thread: threadRef(),
        store: fixtureStore(),
        view: view,
        recall: source,
        now: DateTime.utc(2026, 12, 21, 10, 5),
      ),
    ),
  );
  await tester.pumpAndSettle();
}

/// Opens Search history, searches for [phrase] and waits for the hits.
Future<void> _recall(
  WidgetTester tester,
  ThreadViewState view,
  String phrase,
) async {
  await tester.tap(find.text('Search history'));
  await tester.pumpAndSettle();
  await tester.enterText(find.byType(EditableText), phrase);
  await tester.pump();
  tester.widget<EditableText>(find.byType(EditableText)).onSubmitted!(phrase);
  await tester.pump();
  await tester.pump();
  await tester.pump();
  expect(view.draft, isNotNull);
}

void main() {
  testWidgets('the button says Search history', (tester) async {
    final view = ThreadViewState();
    await _pumpThread(tester, view: view, source: _source());
    expect(find.text('Search history'), findsOneWidget);
    await tester.tap(find.text('Search history'));
    await tester.pumpAndSettle();
    expect(find.text('Search history'), findsWidgets);
  });

  testWidgets('a result in the open conversation says This conversation', (
    tester,
  ) async {
    final view = ThreadViewState()..draft = '';
    await _pumpThread(tester, view: view, source: _source());
    await _recall(tester, view, 'daemon reconnect');
    expect(find.text('This conversation'), findsOneWidget);
    expect(find.text(' · You · 5m'), findsOneWidget);
    expect(find.textContaining('Daemon reconnect decision'), findsNothing);
    expect(find.textContaining('s-1'), findsNothing);
  });

  testWidgets('Quote to draft keeps the existing draft and appends the quote', (
    tester,
  ) async {
    final view = ThreadViewState()..draft = 'prior text';
    String? existing;
    var refs = <RecallRef>[];
    await _pumpThread(
      tester,
      view: view,
      source: _source(
        quote: (selected, draft) async {
          refs = selected;
          existing = draft;
          return RecallQuoteResponse(text: '$draft\n\n[quote]');
        },
      ),
    );
    await _recall(tester, view, 'daemon reconnect');
    expect(find.textContaining('we daemon reconnect'), findsOneWidget);

    await tester.tap(find.text('Select'));
    await tester.pump();
    await tester.tap(find.text('Quote to draft'));
    await tester.pump();
    await tester.pump();

    expect(existing, 'prior text');
    expect(refs.length, 1);
    expect(view.draft, 'prior text\n\n[quote]');
  });

  testWidgets('a refused quote leaves the draft unchanged', (tester) async {
    final view = ThreadViewState()..draft = 'prior text';
    await _pumpThread(
      tester,
      view: view,
      source: _source(
        quote: (refs, existing) async => throw StateError('no room'),
      ),
    );
    await _recall(tester, view, 'daemon reconnect');
    await tester.tap(find.text('Select'));
    await tester.pump();
    await tester.tap(find.text('Quote to draft'));
    await tester.pump();
    await tester.pump();

    expect(view.draft, 'prior text');
    expect(find.textContaining('Quote failed'), findsOneWidget);
  });

  testWidgets('a busy thread still searches and inspects, and quotes only the '
      'draft', (tester) async {
    // threadRef() defaults to a running thread: a turn is in flight.
    final view = ThreadViewState()..draft = 'existing';
    var inspected = false;
    await _pumpThread(
      tester,
      view: view,
      source: _source(
        inspect: (ref, loadMore) async {
          inspected = true;
          return RecallContextResponse(
            ref: ref,
            turns: [
              RecallTurn(
                ref: _ref(3),
                content: 'the matching turn',
                matched: true,
              ),
            ],
          );
        },
      ),
    );
    await _recall(tester, view, 'daemon reconnect');

    // Inspecting works while the turn runs.
    await tester.tap(find.text('Open'));
    await tester.pump();
    await tester.pump();
    expect(inspected, isTrue);
    expect(find.textContaining('the matching turn'), findsOneWidget);

    // Quote to draft updates the unsent composer only: it never sends.
    await tester.tap(find.text('Select'));
    await tester.pump();
    await tester.tap(find.text('Quote to draft'));
    await tester.pump();
    await tester.pump();
    expect(view.draft, 'existing\n\n[quote]');
  });
}
