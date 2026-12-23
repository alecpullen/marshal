import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/factory_job.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/thread/transcript.dart';

import '../../support/reading_fixtures.dart';

Future<void> _pump(
  WidgetTester tester, {
  required StackStore store,
  required ThreadViewState view,
  bool running = false,
  FactoryJob? job,
  Size size = const Size(900, 700),
}) async {
  tester.view.physicalSize = size;
  tester.view.devicePixelRatio = 1;
  addTearDown(tester.view.reset);
  tester.platformDispatcher.accessibilityFeaturesTestValue =
      const FakeAccessibilityFeatures(disableAnimations: true);
  addTearDown(tester.platformDispatcher.clearAccessibilityFeaturesTestValue);
  await tester.pumpWidget(
    EmberApp(
      home: Transcript(store: store, view: view, running: running, job: job),
    ),
  );
  await tester.pumpAndSettle();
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

      await tester.tap(
        find.text('Worked for 13 min · 4 steps', findRichText: true),
      );
      await tester.pumpAndSettle();
      expect(view.openChoice('work:turn:1'), isTrue);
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
    await _pump(tester, store: store, view: view, running: true);
    expect(find.byType(WorkLine), findsOneWidget);
    expect(find.text('2 earlier steps', findRichText: true), findsOneWidget);
    final done = readingStore(runningSnapshot(answered: true));
    await _pump(tester, store: done, view: view);
    expect(view.held('turn:1'), isFalse);
    expect(find.text('Finished step 7'), findsNothing);
    store.dispose();
    done.dispose();
    view.dispose();
  });
}
