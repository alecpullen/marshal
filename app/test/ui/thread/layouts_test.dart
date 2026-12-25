// The two transcript layouts (studio-transcripts §4.7): Bubbles is a chat,
// Flat is a log, a factory worker's is always Flat, and the person's choice is
// kept on the device for each kind.

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/general_model.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/thread/transcript.dart';

import '../../model/support.dart';
import '../../support/marshal_screens.dart';
import '../../support/reading_fixtures.dart';

const _answer = 'The change does what the plan asked.';

/// A finished turn of eight steps.
StackStore _finished() => readingStore(runningSnapshot(answered: true));

Finder _bubbled(String text) => find.ancestor(
  of: find.textContaining(text),
  matching: find.byType(AgentBubble),
);

Future<void> _pump(
  WidgetTester tester,
  Widget child, {
  Size size = const Size(900, 900),
}) async {
  tester.view.physicalSize = size;
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  await tester.pumpWidget(EmberApp(home: child));
  await tester.pumpAndSettle();
}

Transcript _transcript(
  StackStore store, {
  TranscriptKind kind = TranscriptKind.chat,
  ThreadViewState? view,
  GeneralPreferences? preferences,
  FactoryStore? factory,
  bool running = false,
}) => Transcript(
  store: store,
  view: view ?? ThreadViewState(),
  kind: kind,
  preferences: preferences,
  factory: factory,
  running: running,
);

void main() {
  testWidgets('in Bubbles the answer is a bubble with the work folded under '
      'it', (tester) async {
    await _pump(tester, _transcript(_finished()));

    expect(_bubbled(_answer), findsOneWidget);
    expect(find.text('Agent'), findsNothing);
    expect(find.textContaining('Finished step'), findsNothing);
    final work = find.byType(WorkLine);
    expect(tester.widget<WorkLine>(work).quiet, isTrue);
    expect(
      tester.getTopLeft(work).dy,
      greaterThan(tester.getBottomLeft(find.textContaining(_answer)).dy),
    );
    // The person's words are on the right, the agent's on the left.
    expect(
      tester.getTopLeft(find.text('Check the screens.')).dx,
      greaterThan(tester.getTopLeft(find.textContaining(_answer)).dx),
    );
  });

  testWidgets('in Flat the answer is a named row under its steps', (
    tester,
  ) async {
    final view = ThreadViewState()..transcriptLayout = TranscriptLayout.flat;
    await _pump(tester, _transcript(_finished(), view: view));

    expect(find.byType(AgentBubble), findsNothing);
    expect(find.text('You'), findsOneWidget);
    expect(find.text('Agent'), findsOneWidget);
    for (var step = 1; step <= 7; step++) {
      expect(find.text('Finished step $step'), findsOneWidget);
    }
    expect(
      tester.getTopLeft(find.textContaining(_answer)).dy,
      greaterThan(tester.getBottomLeft(find.text('Finished step 7')).dy),
    );
    expect(
      tester.getTopLeft(find.text('Check the screens.')).dx,
      tester.getTopLeft(find.textContaining(_answer)).dx,
    );
  });

  testWidgets('a running chat keeps the live step in view', (tester) async {
    final store = readingStore(runningSnapshot());
    await _pump(tester, _transcript(store, running: true));

    expect(find.text('7 earlier steps', findRichText: true), findsOneWidget);
    expect(_bubbled('The narrow one comes next.'), findsOneWidget);
    expect(_bubbled('now-triage, loading, 390 px'), findsOneWidget);
  });

  testWidgets('a long answer with code and a table fits a phone', (
    tester,
  ) async {
    await _pump(
      tester,
      _transcript(readingStore(longAnswerSnapshot())),
      size: const Size(390, 844),
    );
    expect(find.byType(Table), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  testWidgets('a worker has no choice and is Flat whatever was chosen', (
    tester,
  ) async {
    final preferences = GeneralPreferences(
      chatLayout: 'conversation',
      codingLayout: 'conversation',
    );
    await _pump(
      tester,
      _transcript(
        _finished(),
        kind: TranscriptKind.worker,
        preferences: preferences,
      ),
    );
    expect(find.text('Bubbles'), findsNothing);
    expect(find.byType(AgentBubble), findsNothing);
    expect(find.text('Worker'), findsOneWidget);
  });

  testWidgets('a session the factory lists as a worker’s is a worker’s', (
    tester,
  ) async {
    final fixture = (await tester.runAsync(
      () => ModelFixture.start([
        FixtureHost(name: 'local', factoryItems: [reviewedItem()]),
      ]),
    ))!;
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await tester.runAsync(() => factory.refresh('local'));

    // Its screen calls it a coding session, as an agent's thread does.
    await _pump(
      tester,
      _transcript(
        readingStore(reviewSnapshot()),
        kind: TranscriptKind.coding,
        factory: factory,
      ),
    );
    expect(find.text('Bubbles'), findsNothing);
    expect(find.text('Flat'), findsNothing);
    await tester.pumpWidget(const SizedBox.shrink());
  });

  testWidgets('Factory watch opens in Bubbles', (tester) async {
    tester.view.physicalSize = const Size(1440, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        home: marshalPage(home: marshalHome(), watch: marshalWatch()),
      ),
    );
    // Its running marks never settle, so frames are pumped by hand.
    for (var i = 0; i < 10; i++) {
      await tester.pump(const Duration(milliseconds: 100));
    }
    final transcript = tester.widget<Transcript>(find.byType(Transcript));
    expect(transcript.kind, TranscriptKind.chat);
    expect(find.byType(AgentBubble), findsWidgets);
  });

  testWidgets('the choice comes back, and each kind keeps its own', (
    tester,
  ) async {
    final kept = <String, String>{};
    GeneralPreferences open() => GeneralPreferences(
      chatLayout: kept['layout.talks'],
      codingLayout: kept['layout.coding'],
      save: (key, value) => kept[key] = value,
    );

    await _pump(tester, _transcript(_finished(), preferences: open()));
    await tester.tap(find.text('Flat'));
    await tester.pumpAndSettle();
    expect(kept, {'layout.talks': 'flat'});

    // Another launch, another view.
    await tester.pumpWidget(const SizedBox.shrink());
    final again = open();
    await _pump(tester, _transcript(_finished(), preferences: again));
    expect(find.byType(AgentBubble), findsNothing);

    // A coding session still opens as it did, and keeps its own choice.
    await tester.pumpWidget(const SizedBox.shrink());
    await _pump(
      tester,
      _transcript(_finished(), kind: TranscriptKind.coding, preferences: again),
    );
    expect(find.byType(AgentBubble), findsNothing);
    await tester.tap(find.text('Bubbles'));
    await tester.pumpAndSettle();
    expect(find.byType(AgentBubble), findsOneWidget);
    expect(kept, {'layout.talks': 'flat', 'layout.coding': 'conversation'});
  });

  testWidgets('a choice applies at once to another open transcript of its '
      'kind', (tester) async {
    final preferences = GeneralPreferences();
    await _pump(
      tester,
      Row(
        children: [
          Expanded(child: _transcript(_finished(), preferences: preferences)),
          Expanded(child: _transcript(_finished(), preferences: preferences)),
        ],
      ),
      size: const Size(1440, 900),
    );
    expect(find.byType(AgentBubble), findsNWidgets(2));
    await tester.tap(find.text('Flat').first);
    await tester.pumpAndSettle();
    expect(find.byType(AgentBubble), findsNothing);
  });

  testWidgets('Flat signs the agent once, above its steps, with the time the '
      'turn started', (tester) async {
    for (final running in [true, false]) {
      final view = ThreadViewState()..transcriptLayout = TranscriptLayout.flat;
      final store = readingStore(inlineTranscriptSnapshot());
      await _pump(tester, _transcript(store, view: view, running: running));
      // Two turns, each signed once.
      expect(find.text('Agent'), findsNWidgets(2));
      final speakers = tester
          .widgetList<TranscriptSpeaker>(find.byType(TranscriptSpeaker))
          .toList();
      expect(
        [for (final s in speakers) s.name],
        ['You', 'Agent', 'You', 'Agent'],
      );
      expect(speakers[3].at, speakers[2].at);
      expect(
        tester.getTopLeft(find.text('Agent').last).dy,
        lessThan(tester.getTopLeft(find.text('Verify the retry fix')).dy),
      );
      await tester.pumpWidget(const SizedBox.shrink());
    }
  });

  testWidgets('the answer stands clear of the last step', (tester) async {
    final view = ThreadViewState()..transcriptLayout = TranscriptLayout.flat;
    await _pump(tester, _transcript(_finished(), view: view));
    final step = find.ancestor(
      of: find.text('Looking at the screens'),
      matching: find.byType(StepHeader),
    );
    expect(
      tester.getTopLeft(find.textContaining(_answer)).dy -
          tester.getBottomLeft(step).dy,
      greaterThanOrEqualTo(Space.s12),
    );
    expect(find.text('Agent'), findsOneWidget);
  });

  testWidgets('a call in a log is one indent in and runs to the edge', (
    tester,
  ) async {
    final view = ThreadViewState()
      ..transcriptLayout = TranscriptLayout.flat
      ..revealOpen('step:step:verify-retry');
    final store = readingStore(inlineTranscriptSnapshot());
    await _pump(tester, _transcript(store, view: view, running: true));
    final call = tester.getRect(find.byType(ToolRow));
    final step = tester.getRect(find.byType(StepHeader));
    expect(call.left, step.left);
    expect(call.right, step.right);
    expect(
      tester.getTopRight(find.byIcon(Glyphs.chevron_right)).dx,
      moreOrLessEquals(call.right - Space.s8, epsilon: 1),
    );
  });
}
