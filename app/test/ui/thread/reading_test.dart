import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/parked_transcript_store.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/selection.dart';
import 'package:marshal_app/src/ui/floor/parked_transcript_body.dart';
import 'package:marshal_app/src/ui/thread/link_scope.dart';
import 'package:marshal_app/src/model/factory_job.dart';
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/thread/transcript.dart';

import '../../model/support.dart';
import '../../support/reading_fixtures.dart';

Future<void> _pump(
  WidgetTester tester, {
  required StackStore store,
  required ThreadViewState view,
  bool running = false,
  FactoryJob? job,
  Size size = const Size(900, 700),
  TranscriptKind kind = TranscriptKind.coding,
}) async {
  tester.view.physicalSize = size;
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  tester.platformDispatcher.accessibilityFeaturesTestValue =
      const FakeAccessibilityFeatures(disableAnimations: true);
  addTearDown(tester.platformDispatcher.clearAccessibilityFeaturesTestValue);
  await tester.pumpWidget(
    EmberApp(
      home: Transcript(
        kind: kind,
        store: store,
        view: view,
        running: running,
        job: job,
      ),
    ),
  );
  await tester.pumpAndSettle();
}

/// Lets the fixture's loopback reads land between frames.
Future<void> _settleIo(WidgetTester tester) async {
  for (var i = 0; i < 10; i++) {
    await tester.runAsync(
      () => Future<void>.delayed(const Duration(milliseconds: 10)),
    );
    await tester.pump();
  }
  await tester.pumpAndSettle();
}

/// A factory store that has listed [item] from a fixture daemon.
Future<(FactoryStore, ModelFixture)> _factory(
  WidgetTester tester,
  FactoryItem item,
) async {
  final fixture = (await tester.runAsync(
    () => ModelFixture.start([
      FixtureHost(name: 'local', factoryItems: [item]),
    ]),
  ))!;
  final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
  addTearDown(factory.dispose);
  await tester.runAsync(() => factory.refresh('local'));
  return (factory, fixture);
}

void main() {
  testWidgets('a factory review answers on the first screen, at both widths', (
    tester,
  ) async {
    for (final size in const [Size(1440, 900), Size(390, 844)]) {
      final store = readingStore(reviewSnapshot());
      final view = ThreadViewState();
      await _pump(
        tester,
        store: store,
        view: view,
        job: reviewJob(),
        size: size,
      );
      expect(find.text('Review R6, round 1'), findsOneWidget);
      final heading = find.text('Nothing must be fixed · 6 nits');
      expect(tester.getBottomLeft(heading).dy, lessThan(size.height));
      // The factory's prompt is not drawn as a person's words.
      expect(find.byType(TurnPrompt), findsNothing);
      expect(find.textContaining('passed'), findsNothing);

      // A worker’s transcript is a log: its steps are in line, and its work
      // line folds them.
      await tester.tap(
        find.text('Worked for 13 min · 4 steps', findRichText: true),
      );
      await tester.pumpAndSettle();
      expect(view.openChoice('work:turn:1'), isFalse);
      await tester.pumpWidget(const SizedBox.shrink());
      store.dispose();
      view.dispose();
    }
  });

  testWidgets('a long prompt takes no more than a quarter of a phone, and '
      'shows all of it on request', (tester) async {
    final store = readingStore(reviewSnapshot());
    final view = ThreadViewState();
    await _pump(tester, store: store, view: view, size: const Size(390, 844));
    expect(
      tester.getSize(find.byType(TaskCard)).height,
      lessThanOrEqualTo(844 / 4),
    );
    expect(find.textContaining('Rule 30:'), findsNothing);
    await tester.tap(find.text('Show it all'));
    await tester.pumpAndSettle();
    expect(find.textContaining('Rule 30:'), findsOneWidget);
    store.dispose();
    view.dispose();
  });

  testWidgets('find reaches a word inside a folded call', (tester) async {
    final store = readingStore(reviewSnapshot());
    final view = ThreadViewState();
    await _pump(tester, store: store, view: view);
    expect(find.textContaining('the plan needle'), findsNothing);

    view
      ..openFind()
      ..findQuery = 'needle';
    await tester.pumpAndSettle();
    view.nextMatch();
    await tester.pumpAndSettle();
    expect(find.textContaining('the plan needle'), findsOneWidget);
    store.dispose();
    view.dispose();
  });

  testWidgets('nothing moves when a turn finishes under a person who '
      'scrolled up', (tester) async {
    final store = readingStore(runningSnapshot(steps: 30));
    final view = ThreadViewState()..setOpen('earlier:turn:1', true);
    await _pump(tester, store: store, view: view, running: true);
    await tester.drag(find.byType(ListView), const Offset(0, 300));
    await tester.pumpAndSettle();
    expect(view.following, isFalse);
    final row = find.text('Finished step 20');
    final before = tester.getTopLeft(row).dy;

    final done = readingStore(runningSnapshot(steps: 30, answered: true));
    await _pump(tester, store: done, view: view);
    expect(tester.getTopLeft(row).dy, before);
    expect(view.held('turn:1'), isTrue);

    // Leaving the thread lets it fold.
    await tester.pumpWidget(const SizedBox.shrink());
    expect(view.held('turn:1'), isFalse);
    store.dispose();
    done.dispose();
    view.dispose();
  });

  testWidgets('a turn that finishes at the live end folds', (tester) async {
    final store = readingStore(runningSnapshot());
    final view = ThreadViewState();
    await _pump(
      tester,
      store: store,
      view: view,
      running: true,
      kind: TranscriptKind.chat,
    );
    expect(find.byType(WorkLine), findsOneWidget);
    expect(find.text('7 earlier steps', findRichText: true), findsOneWidget);
    final done = readingStore(runningSnapshot(answered: true));
    await _pump(tester, store: done, view: view, kind: TranscriptKind.chat);
    expect(view.held('turn:1'), isFalse);
    expect(find.text('Finished step 7'), findsNothing);
    store.dispose();
    done.dispose();
    view.dispose();
  });

  testWidgets('reads a worker’s job from its work item, and lets it go', (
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
    final store = readingStore(reviewSnapshot());
    final view = ThreadViewState();
    String? opened;

    await tester.pumpWidget(
      EmberApp(
        home: Transcript(
          kind: TranscriptKind.coding,
          store: store,
          view: view,
          running: false,
          factory: factory,
          onOpenChanges: (_, id) => opened = id,
        ),
      ),
    );
    await _settleIo(tester);

    expect(find.text('Review R6, round 1'), findsOneWidget);
    expect(find.text('Nothing must be fixed · 1 nit'), findsOneWidget);
    await tester.tap(find.text('Changes to review'));
    expect(opened, reviewedItem().id);
    await tester.tap(find.text('Plan'));
    await _settleIo(tester);
    expect(find.byType(Sheet), findsOneWidget);

    await tester.pumpWidget(const SizedBox.shrink());
    store.dispose();
    view.dispose();
  });

  testWidgets('a copy across a folded turn holds what is shown and nothing '
      'hidden', (tester) async {
    String? clipboard;
    tester.binding.defaultBinaryMessenger.setMockMethodCallHandler(
      SystemChannels.platform,
      (call) async {
        if (call.method == 'Clipboard.setData') {
          clipboard = (call.arguments as Map)['text'] as String?;
        }
        return null;
      },
    );
    final store = readingStore(reviewSnapshot());
    // The log opens with a turn's work shown, so it is folded first.
    final view = ThreadViewState()..setOpen('work:turn:1', false);
    final selection = TranscriptSelection(textOf: store.plainText);
    await tester.pumpWidget(
      EmberApp(
        home: Transcript(
          kind: TranscriptKind.coding,
          store: store,
          view: view,
          selection: selection,
          running: false,
        ),
      ),
    );
    await tester.pumpAndSettle();

    selection.selectAll(selection.drawn!);
    clipboard = selection.copy(store, selection.drawn!);

    // The card's first paragraph and the answer are on screen.
    expect(clipboard, contains('You are reviewing the finished change'));
    expect(clipboard, contains('The change does what the plan asked.'));
    // The rest of the prompt, the steps and their calls are folded.
    for (final hidden in [
      'Rule 30',
      'Reading the plan',
      'docs/plan.md',
      'the plan needle',
      'go test',
    ]) {
      expect(clipboard, isNot(contains(hidden)), reason: hidden);
    }

    // Opening the work shows its steps, and still not their calls.
    view.setOpen('work:turn:1', true);
    await tester.pumpAndSettle();
    selection.selectAll(selection.drawn!);
    clipboard = selection.copy(store, selection.drawn!);
    expect(clipboard, contains('Reading the plan'));
    expect(clipboard, isNot(contains('docs/plan.md')));
    store.dispose();
    view.dispose();
    selection.dispose();
  });

  testWidgets('a finished transcript opens at its answer, a running one at '
      'its end', (tester) async {
    final long = List.generate(
      60,
      (i) => 'Paragraph $i of a long answer.',
    ).join('\n\n');
    final finished = readingStore(reviewSnapshot(answer: long));
    final view = ThreadViewState();
    await _pump(tester, store: finished, view: view);
    final position = tester
        .state<ScrollableState>(find.byType(Scrollable).first)
        .position;
    expect(position.pixels, 0);
    expect(position.maxScrollExtent, greaterThan(0));
    expect(find.text('Paragraph 0 of a long answer.'), findsOneWidget);
    expect(find.text('Jump to live'), findsNothing);
    await tester.pumpWidget(const SizedBox.shrink());
    view.dispose();

    final running = readingStore(runningSnapshot(steps: 30));
    final live = ThreadViewState()..setOpen('earlier:turn:1', true);
    await _pump(tester, store: running, view: live, running: true);
    final end = tester
        .state<ScrollableState>(find.byType(Scrollable).first)
        .position;
    expect(end.maxScrollExtent, greaterThan(0));
    expect(end.pixels, end.maxScrollExtent);
    finished.dispose();
    running.dispose();
    live.dispose();
  });

  testWidgets('a pull request named in a thread’s answer opens its item', (
    tester,
  ) async {
    final item = reviewedItem(reviewed: false, pull: 412);
    final (factory, _) = await _factory(tester, item);
    final store = readingStore(
      reviewSnapshot(answer: 'Fixed in #412, not in #999.'),
    );
    final view = ThreadViewState();
    final opened = <Place>[];
    await tester.pumpWidget(
      EmberApp(
        home: LinkScope(
          open: opened.add,
          factory: factory,
          child: Transcript(
            kind: TranscriptKind.coding,
            factory: factory,
            store: store,
            view: view,
            running: false,
            // A thread that names no project: the worker's work item does.
            home: (host: 'local', project: ''),
          ),
        ),
      ),
    );
    await _settleIo(tester);

    await tester.tapOnText(find.textRange.ofSubstring('#412'));
    expect(opened, [Place.floorWithItem('local', item.id)]);
    await tester.tapOnText(find.textRange.ofSubstring('#999'));
    expect(opened, hasLength(1));

    await tester.pumpWidget(const SizedBox.shrink());
    store.dispose();
    view.dispose();
  });

  testWidgets('a pull request named by a parked worker opens its item', (
    tester,
  ) async {
    final item = reviewedItem(reviewed: false, pull: 412);
    final (factory, _) = await _factory(tester, item);
    final parked = ParkedTranscriptStore.preset(
      status: ParkedTranscriptStatus.ready,
      snapshot: reviewSnapshot(answer: 'Opened #412.'),
      readAt: DateTime.utc(2026, 12, 10, 9, 26),
    );
    final opened = <Place>[];
    await tester.pumpWidget(
      EmberApp(
        home: LinkScope(
          open: opened.add,
          factory: factory,
          child: ParkedTranscriptBody(
            store: parked,
            density: Density.reading,
            now: DateTime.utc(2026, 12, 10, 9, 30),
            host: 'local',
            live: () => const SizedBox.shrink(),
          ),
        ),
      ),
    );
    await _settleIo(tester);

    await tester.tapOnText(find.textRange.ofSubstring('#412'));
    expect(opened, [Place.floorWithItem('local', item.id)]);

    await tester.pumpWidget(const SizedBox.shrink());
    parked.dispose();
  });
}
