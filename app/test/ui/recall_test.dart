import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/recall_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/recall/recall_panel.dart';

/// The Recall panel (ML-05): the opening prompt makes no call, a literal
/// phrase lists its matches with their source, a partial search warns beside
/// the hits, an empty result names the corpus searched, a failed search is an
/// error state with a retry, and opening a hit labels the match and its
/// neighbours with load-more on each side.
RecallRef _ref(int turnSeq) => RecallRef(
  sessionID: 's-1',
  generationID: 'g-1',
  generationSeq: 2,
  turnSeq: turnSeq,
  role: 'user',
  createdAt: '2026-12-21T10:00:00Z',
);

RecallHit _hit(int turnSeq, String match) => RecallHit(
  ref: _ref(turnSeq),
  snippet: RecallSnippet(
    before: 'we ',
    match: match,
    after: ' again',
    omittedBefore: true,
    omittedAfter: true,
  ),
  score: 2,
);

RecallSource _source({
  Future<RecallResponse> Function(String, String?)? search,
  Future<RecallContextResponse> Function(RecallRef, String?)? inspect,
  Future<RecallQuoteResponse> Function(List<RecallRef>, String)? quote,
}) => RecallSource(
  search: search ?? (query, cursor) async => const RecallResponse(total: 0),
  inspect: inspect ?? (ref, loadMore) async => RecallContextResponse(ref: ref),
  quote: quote ?? (refs, existing) async => RecallQuoteResponse(text: existing),
);

Future<void> _pump(
  WidgetTester tester, {
  required RecallSource source,
  String Function()? draft,
  void Function(String text)? onQuote,
}) async {
  await tester.pumpWidget(
    EmberApp(
      brightness: Brightness.light,
      home: RecallPanel(
        source: source,
        draft: draft ?? () => '',
        onQuote: onQuote ?? (_) {},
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
  testWidgets('opening makes no call and shows the prompt', (tester) async {
    var called = false;
    await _pump(
      tester,
      source: _source(
        search: (query, cursor) async {
          called = true;
          return const RecallResponse(total: 0);
        },
      ),
    );
    expect(called, isFalse);
    expect(find.textContaining('for a phrase'), findsOneWidget);
  });

  testWidgets('a literal phrase lists matches with their source', (
    tester,
  ) async {
    await _pump(
      tester,
      source: _source(
        search: (query, cursor) async =>
            RecallResponse(hits: [_hit(3, 'daemon reconnect')], total: 1),
      ),
    );
    await _submit(tester, 'daemon reconnect');
    expect(find.textContaining('we daemon reconnect'), findsOneWidget);
    expect(find.textContaining('session s-1'), findsOneWidget);
    expect(find.textContaining('generation 2 · turn 3'), findsOneWidget);
    expect(find.textContaining('…'), findsWidgets);
  });

  testWidgets('a partial search warns beside the hits', (tester) async {
    await _pump(
      tester,
      source: _source(
        search: (query, cursor) async => RecallResponse(
          hits: [_hit(3, 'daemon reconnect')],
          unavailable: const ['live'],
          total: 1,
        ),
      ),
    );
    await _submit(tester, 'daemon reconnect');
    expect(find.textContaining('we daemon reconnect'), findsOneWidget);
    expect(
      find.textContaining('Partial results — unavailable: live'),
      findsOneWidget,
    );
  });

  testWidgets('an empty result names the corpus searched', (tester) async {
    await _pump(tester, source: _source());
    await _submit(tester, 'nothing');
    expect(
      find.textContaining('live transcripts and archived generations'),
      findsOneWidget,
    );
  });

  testWidgets('a failed search shows an error state with a retry', (
    tester,
  ) async {
    await _pump(
      tester,
      source: _source(
        search: (query, cursor) async => throw StateError('down'),
      ),
    );
    await _submit(tester, 'daemon reconnect');
    final shown = tester
        .widgetList<StateMessage>(find.byType(StateMessage))
        .map((m) => m.kind)
        .toList();
    expect(shown, contains(StateKind.error));
  });

  testWidgets('opening a hit labels the match and its neighbours', (
    tester,
  ) async {
    await _pump(
      tester,
      source: _source(
        search: (query, cursor) async =>
            RecallResponse(hits: [_hit(3, 'daemon reconnect')], total: 1),
        inspect: (ref, loadMore) async => RecallContextResponse(
          ref: ref,
          turns: [
            RecallTurn(ref: _ref(2), content: 'before the phrase'),
            RecallTurn(
              ref: _ref(3),
              content: 'the matching turn',
              matched: true,
            ),
            RecallTurn(ref: _ref(4), content: 'after the phrase'),
          ],
          moreBefore: true,
          moreAfter: true,
        ),
      ),
    );
    await _submit(tester, 'daemon reconnect');
    await tester.tap(find.text('Open'));
    await tester.pump();
    await tester.pump();
    expect(find.textContaining('Match ·'), findsOneWidget);
    expect(find.textContaining('Before ·'), findsOneWidget);
    expect(find.textContaining('After ·'), findsOneWidget);
    expect(find.textContaining('the matching turn'), findsOneWidget);
    expect(find.text('Load earlier turns'), findsOneWidget);
    expect(find.text('Load later turns'), findsOneWidget);
  });
}
