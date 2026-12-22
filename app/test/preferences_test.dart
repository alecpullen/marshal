import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/preferences_model.dart';
import 'package:marshal_app/src/model/suggestions_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/library/preferences_section.dart';

const _pending = PreferenceEntry(
  id: 'p-1',
  state: 'pending',
  origin: 'reflection',
  text: 'run the focused tests first',
  originalText: 'run the focused tests first',
  rationale: 'user asked and the test passed',
  revision: 1,
  sources: [
    PreferenceSource(
      origin: 'reflection',
      sessionID: 'sess-1',
      generation: 'gen-1',
      reflectionID: '7',
      rationale: 'user asked and the test passed',
      citations: [PreferenceCitation(turn: 'Turns 1', accessible: true)],
    ),
  ],
  createdAt: '2026-11-17T03:00:00Z',
  updatedAt: '2026-11-17T03:05:00Z',
);

const _unavailable = PreferenceEntry(
  id: 'p-2',
  state: 'pending',
  origin: 'reflection',
  text: 'name test files after the behaviour',
  originalText: 'name test files after the behaviour',
  rationale: 'user asked and the test passed',
  revision: 1,
  sources: [
    PreferenceSource(
      origin: 'reflection',
      sessionID: 'sess-1',
      generation: 'gen-1',
      reflectionID: '8',
      rationale: 'user asked and the test passed',
      citations: [PreferenceCitation(turn: 'Turns 2', accessible: false)],
    ),
  ],
  createdAt: '2026-11-17T03:00:00Z',
  updatedAt: '2026-11-17T03:05:00Z',
);

const _manual = PreferenceEntry(
  id: 'p-3',
  state: 'active',
  origin: 'manual',
  text: 'keep commits small and focused',
  revision: 1,
  createdAt: '2026-11-17T03:00:00Z',
  updatedAt: '2026-11-17T03:05:00Z',
);

const _confirmed = PreferenceEntry(
  id: 'p-4',
  state: 'active',
  origin: 'reflection',
  text: 'prefer short file names',
  originalText: 'prefer short file names',
  rationale: 'user asked and the test passed',
  revision: 2,
  sources: [
    PreferenceSource(
      origin: 'reflection',
      sessionID: 'sess-1',
      generation: 'gen-1',
      reflectionID: '7',
      rationale: 'user asked and the test passed',
      citations: [PreferenceCitation(turn: 'Turns 1', accessible: true)],
    ),
  ],
  createdAt: '2026-11-17T03:00:00Z',
  updatedAt: '2026-11-17T03:05:00Z',
);

const _forgotten = PreferenceEntry(
  id: 'p-9',
  state: 'forgotten',
  origin: 'reflection',
  text: '',
  revision: 3,
  sources: [
    PreferenceSource(
      origin: 'reflection',
      sessionID: 'sess-1',
      generation: 'gen-1',
      reflectionID: '7',
    ),
  ],
  resolvedAt: '2026-11-17T03:06:00Z',
  createdAt: '2026-11-17T03:00:00Z',
  updatedAt: '2026-11-17T03:05:00Z',
);

PreferenceEntry _resolved(String id, String state) => PreferenceEntry(
  id: id,
  state: state,
  origin: 'reflection',
  text: 'use the shared cache',
  originalText: 'use the shared cache',
  rationale: 'user asked and the test passed',
  revision: 2,
  resolvedAt: '2026-11-17T03:06:00Z',
  createdAt: '2026-11-17T03:00:00Z',
  updatedAt: '2026-11-17T03:05:00Z',
);

Future<void> _pump(WidgetTester tester, PreferencesSection section) =>
    tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SingleChildScrollView(
          padding: const EdgeInsets.all(Space.s20),
          child: section,
        ),
      ),
    );

PreferencesSection _section({
  List<PreferenceEntry> entries = const [_pending],
  String? unavailable,
  String? error,
  StateKind? state,
  bool stale = false,
  SuggestionsModel? suggestions,
}) => PreferencesSection(
  model: PreferencesModel.fixture(
    entries,
    project: '/home/u/marshal',
    unavailable: unavailable,
    error: error,
    stale: stale,
  ),
  state: state,
  suggestions: suggestions,
);

void main() {
  testWidgets('a pending proposal shows its actions and evidence', (
    tester,
  ) async {
    await _pump(tester, _section());
    expect(find.text('Pending proposals'), findsOneWidget);
    expect(find.text('run the focused tests first'), findsOneWidget);
    expect(find.text('pending · tentative'), findsOneWidget);
    expect(find.text('user asked and the test passed'), findsOneWidget);
    expect(find.text('Turns 1 · available'), findsOneWidget);
    expect(find.text('Approve'), findsOneWidget);
    expect(find.text('Edit'), findsOneWidget);
    expect(find.text('Dismiss'), findsOneWidget);
    expect(find.byType(StateMessage), findsNothing);
  });

  testWidgets('a manual preference names the author and shows no evidence', (
    tester,
  ) async {
    await _pump(tester, _section(entries: const [_manual]));
    expect(find.text('Active preferences'), findsOneWidget);
    expect(find.text('keep commits small and focused'), findsOneWidget);
    expect(find.text('active · author: you'), findsOneWidget);
    expect(find.text('Turns 1 · available'), findsNothing);
    expect(find.text('user asked and the test passed'), findsNothing);
    expect(find.text('Edit'), findsOneWidget);
    expect(find.text('Forget'), findsOneWidget);
    expect(find.text('Dismiss'), findsNothing);
  });

  testWidgets('a confirmed preference shows its rationale and sources', (
    tester,
  ) async {
    await _pump(tester, _section(entries: const [_confirmed]));
    expect(find.text('active · confirmed'), findsOneWidget);
    expect(find.text('prefer short file names'), findsOneWidget);
    expect(find.text('user asked and the test passed'), findsOneWidget);
    expect(find.text('Turns 1 · available'), findsOneWidget);
    expect(find.text('Edit'), findsOneWidget);
    expect(find.text('Forget'), findsOneWidget);
  });

  testWidgets('a forgotten tombstone keeps no wording, rationale or citation', (
    tester,
  ) async {
    await _pump(tester, _section(entries: const [_forgotten]));
    expect(find.text('Resolved history'), findsOneWidget);
    expect(find.text('forgotten · no wording kept'), findsOneWidget);
    expect(find.text('user asked and the test passed'), findsNothing);
    expect(find.text('Turns 1 · available'), findsNothing);
    expect(find.text('Edit'), findsNothing);
    expect(find.text('Forget'), findsNothing);
  });

  testWidgets('dismissed history is readable', (tester) async {
    await _pump(tester, _section(entries: [_resolved('p-5', 'dismissed')]));
    expect(find.text('dismissed · use the shared cache'), findsOneWidget);
    expect(find.text('Resolved history'), findsOneWidget);
    expect(find.text('Approve'), findsNothing);
  });

  testWidgets('covered history is readable', (tester) async {
    await _pump(tester, _section(entries: [_resolved('p-6', 'covered')]));
    expect(find.text('covered · use the shared cache'), findsOneWidget);
    expect(find.text('Resolved history'), findsOneWidget);
    expect(find.text('Approve'), findsNothing);
  });

  testWidgets('an unavailable source disables approval', (tester) async {
    await _pump(tester, _section(entries: const [_unavailable]));
    expect(find.text('source unavailable'), findsWidgets);
    final approve = tester.widget<Btn>(find.widgetWithText(Btn, 'Approve'));
    expect(approve.onTap, isNull);
    final dismiss = tester.widget<Btn>(find.widgetWithText(Btn, 'Dismiss'));
    expect(dismiss.onTap, isNotNull);
  });

  testWidgets('an empty ledger says no preferences are kept yet', (
    tester,
  ) async {
    await _pump(tester, _section(entries: const []));
    final empty = tester.widgetList<StateMessage>(find.byType(StateMessage));
    expect(empty.map((m) => m.kind), contains(StateKind.empty));
  });

  testWidgets('an unavailable ledger shows the unavailable state', (
    tester,
  ) async {
    await _pump(
      tester,
      _section(
        entries: const [],
        unavailable: 'preferences unavailable: no host-local preference ledger',
      ),
    );
    final unavailable = tester.widgetList<StateMessage>(
      find.byType(StateMessage),
    );
    expect(unavailable.map((m) => m.kind), contains(StateKind.unavailable));
  });

  testWidgets('a read failure shows the error state', (tester) async {
    await _pump(
      tester,
      _section(entries: const [], error: 'The preference ledger is locked.'),
    );
    final error = tester.widgetList<StateMessage>(find.byType(StateMessage));
    expect(error.map((m) => m.kind), contains(StateKind.error));
    expect(find.text('The preference ledger is locked.'), findsOneWidget);
  });

  testWidgets('every required state renders without throwing', (tester) async {
    await _pump(tester, _section(state: StateKind.loading, entries: const []));
    expect(find.byType(StateMessage), findsOneWidget);
    await _pump(tester, _section(state: StateKind.stale, entries: const []));
    expect(find.byType(StateMessage), findsOneWidget);
    await _pump(
      tester,
      _section(state: StateKind.unavailable, entries: const []),
    );
    expect(find.byType(StateMessage), findsOneWidget);
    await _pump(tester, _section(state: StateKind.error, entries: const []));
    expect(find.byType(StateMessage), findsOneWidget);
  });

  testWidgets('a stale revision disables every action', (tester) async {
    await _pump(tester, _section(stale: true, entries: const [_pending]));
    for (final label in ['Approve', 'Dismiss', 'Edit', 'Write a preference']) {
      final button = tester.widget<Btn>(find.widgetWithText(Btn, label));
      expect(
        button.onTap,
        isNull,
        reason: '$label must be disabled after a stale revision',
      );
    }
    final states = tester.widgetList<StateMessage>(find.byType(StateMessage));
    expect(states.map((m) => m.kind), contains(StateKind.stale));
  });

  testWidgets('a manual preference can be written from the section', (
    tester,
  ) async {
    await _pump(tester, _section(entries: const []));
    expect(find.text('Write a preference'), findsOneWidget);
    final button = tester.widget<Btn>(
      find.widgetWithText(Btn, 'Write a preference'),
    );
    expect(button.onTap, isNotNull);
  });

  testWidgets('a reconciliation failure keeps its entries and its reason', (
    tester,
  ) async {
    await _pump(
      tester,
      _section(
        entries: const [_pending],
        unavailable: 'preference reconciliation failed: corrupt row',
      ),
    );
    expect(find.text('run the focused tests first'), findsOneWidget);
    expect(
      find.textContaining('preference reconciliation failed'),
      findsOneWidget,
    );
    expect(find.text('pending · tentative'), findsOneWidget);
  });

  testWidgets('a pending suggestion offers conversion', (tester) async {
    final suggestions = SuggestionsModel.fixture(
      const [
        SuggestionEntry(
          id: 7,
          kind: 'fact',
          state: 'pending',
          originalLesson: 'check the package first',
          lesson: 'check the package first',
          revision: 1,
          sourceAvailable: true,
          createdAt: '2026-11-17T03:00:00Z',
          updatedAt: '2026-11-17T03:05:00Z',
        ),
      ],
      const [],
      project: '/home/u/marshal',
    );
    await _pump(tester, _section(entries: const [], suggestions: suggestions));
    expect(find.text('Convert a suggestion'), findsOneWidget);
    final button = tester.widget<Btn>(
      find.widgetWithText(Btn, 'Convert a suggestion'),
    );
    expect(button.onTap, isNotNull);
  });
}
