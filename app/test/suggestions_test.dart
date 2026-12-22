import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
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

SuggestionEntry _resolved(int id, String state) => SuggestionEntry(
  id: id,
  kind: 'decision',
  state: state,
  originalLesson: 'use the shared cache',
  lesson: 'use the shared cache',
  revision: 2,
  memoryID: 9,
  sourceAvailable: true,
  createdAt: '2026-11-17T03:00:00Z',
  updatedAt: '2026-11-17T03:05:00Z',
  resolvedAt: '2026-11-17T03:06:00Z',
);

Future<void> _pump(WidgetTester tester, SuggestionsSection section) =>
    tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SingleChildScrollView(
          padding: const EdgeInsets.all(Space.s20),
          child: section,
        ),
      ),
    );

SuggestionsSection _section({
  List<SuggestionEntry> pending = const [_pending],
  List<SuggestionEntry> resolved = const [],
  String? error,
  StateKind? state,
}) => SuggestionsSection(
  model: SuggestionsModel.fixture(
    pending,
    resolved,
    project: '/home/u/marshal',
    error: error,
  ),
  state: state,
);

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
    final empty = tester.widgetList<StateMessage>(
      find.byType(StateMessage),
    );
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
    final approve = tester.widget<Btn>(
      find.widgetWithText(Btn, 'Approve'),
    );
    expect(approve.onTap, isNull);
    final dismiss = tester.widget<Btn>(
      find.widgetWithText(Btn, 'Dismiss'),
    );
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
    final error = tester.widgetList<StateMessage>(
      find.byType(StateMessage),
    );
    expect(error.map((m) => m.kind), contains(StateKind.error));
    expect(
      find.text('The daemon has no database for this project.'),
      findsOneWidget,
    );
  });
}
