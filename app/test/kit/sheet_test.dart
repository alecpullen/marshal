import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  Sheet sheet({List<Widget>? actions}) => Sheet(
    title: 'Start work',
    actions:
        actions ??
        [
          Btn.primary('Start agent', onTap: () {}),
          Btn('Keep editing', onTap: () {}),
        ],
    child: const Text('What do you want done?'),
  );

  Future<void> open(
    WidgetTester tester, {
    double width = 1200,
    Sheet? content,
  }) async {
    await pumpKit(
      tester,
      Builder(
        builder: (context) => Btn(
          'Open',
          onTap: () => Sheet.show<void>(context, content ?? sheet()),
        ),
      ),
      width: width,
      height: 800,
    );
    await tester.tap(find.text('Open'));
    await tester.pumpAndSettle();
  }

  testWidgets('dims what is behind it with the scrim', (tester) async {
    await open(tester);
    final barrier = tester.widget<ModalBarrier>(find.byType(ModalBarrier).last);
    expect(barrier.color, tokens().scrim);
    expect(barrier.color!.a, greaterThan(0));
  });

  testWidgets('a dialog in the middle of a wide window', (tester) async {
    await open(tester);
    expect(find.text('Start work'), findsOneWidget);
    expect(find.text('What do you want done?'), findsOneWidget);
    final title = tokens().title;
    expect(styleOf(tester, 'Start work').fontSize, title.fontSize);
    final centre = tester.getCenter(find.byType(Sheet));
    expect(centre.dx, closeTo(600, 1));
    expect(tester.getSize(find.byType(Sheet)).width, Layout.reading);
  });

  testWidgets('a bottom sheet across a narrow window', (tester) async {
    await open(tester, width: 390);
    final rect = tester.getRect(find.byType(Sheet));
    expect(rect.bottom, closeTo(800, 2));
    expect(rect.width, closeTo(390, 2));
    expect(tester.takeException(), isNull);
  });

  testWidgets('the close button, Escape and a click outside close it', (
    tester,
  ) async {
    await open(tester);
    await tester.tap(find.byType(IconBtn));
    await tester.pump();
    expect(find.text('Start work'), findsNothing);

    await tester.tap(find.text('Open'));
    await tester.pump();
    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await tester.pump();
    expect(find.text('Start work'), findsNothing);

    await tester.tap(find.text('Open'));
    await tester.pump();
    await tester.tapAt(const Offset(10, 790));
    await tester.pump();
    expect(find.text('Start work'), findsNothing);
  });

  testWidgets('the close button is named', (tester) async {
    await open(tester);
    expect(tester.widget<IconBtn>(find.byType(IconBtn)).tooltip, 'Close');
  });

  testWidgets('a primary action that is not first is refused', (tester) async {
    await open(
      tester,
      content: sheet(
        actions: [
          Btn('Keep editing', onTap: () {}),
          Btn.primary('Start agent', onTap: () {}),
        ],
      ),
    );
    expect(tester.takeException(), isA<AssertionError>());
  });

  testWidgets('headerTrailing renders between title and close button', (
    tester,
  ) async {
    await open(
      tester,
      content: const Sheet(
        title: 'Agent transcript',
        headerTrailing: Pill('Running'),
        child: Text('Body'),
      ),
    );
    final titleRect = tester.getRect(find.text('Agent transcript'));
    final trailingRect = tester.getRect(find.text('Running'));
    final closeRect = tester.getRect(find.byType(IconBtn));
    expect(trailingRect.left, greaterThanOrEqualTo(titleRect.left));
    expect(closeRect.left, greaterThan(trailingRect.right));
  });

  testWidgets('scrollable: false omits outer SingleChildScrollView', (
    tester,
  ) async {
    await open(
      tester,
      content: Sheet(
        title: 'Live stream',
        scrollable: false,
        child: Column(
          children: [
            Expanded(
              child: ListView(children: const [Text('Turn 1'), Text('Turn 2')]),
            ),
            const Text('Pinned footer'),
          ],
        ),
      ),
    );
    expect(find.byType(SingleChildScrollView), findsNothing);
    expect(find.text('Turn 1'), findsOneWidget);
    expect(find.text('Pinned footer'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  testWidgets('custom maxWidth widens the modal on wide windows', (
    tester,
  ) async {
    await open(
      tester,
      width: 1400,
      content: const Sheet(
        title: 'Wide modal',
        maxWidth: Layout.page,
        child: Text('Expanded workspace'),
      ),
    );
    expect(tester.getSize(find.byType(Sheet)).width, Layout.page);
  });

  group('fullHeightNarrow', () {
    // The item sheet a phone opens (floor-attention D5, D10): a whole screen's
    // worth of content, so it takes the height rather than growing into one.
    Future<void> openFull(
      WidgetTester tester, {
      double width = 390,
      double height = 800,
      Widget? body,
    }) async {
      await pumpKit(
        tester,
        Builder(
          builder: (context) => Btn(
            'Open',
            onTap: () => Sheet.show<void>(
              context,
              Sheet(
                title: 'Fix the flaky check',
                fullHeightNarrow: true,
                child: body ?? const Text('The ask'),
              ),
            ),
          ),
        ),
        width: width,
        height: height,
      );
      await tester.tap(find.text('Open'));
      await tester.pumpAndSettle();
    }

    testWidgets('a full-height sheet fills a phone', (tester) async {
      await openFull(tester);
      final rect = tester.getRect(find.byType(Sheet));
      expect(rect.bottom, closeTo(800, 2));
      expect(rect.top, closeTo(Space.s32, 2));
      expect(rect.width, closeTo(390, 2));
      expect(tester.takeException(), isNull);
    });

    testWidgets('a full-height sheet is centred and sized as before on a wide '
        'window', (tester) async {
      await openFull(tester, width: 1200, height: 800);
      expect(find.byKey(sheetHandleKey), findsNothing);
      final rect = tester.getRect(find.byType(Sheet));
      expect(rect.width, Layout.reading);
      expect(rect.center.dx, closeTo(600, 1));
      // Shorter than the window: it grew to its content, as every sheet does.
      expect(rect.height, lessThan(800 - Space.s32));
    });

    testWidgets('a swipe down on the handle closes the sheet', (tester) async {
      await openFull(tester);
      expect(find.text('Fix the flaky check'), findsOneWidget);
      await tester.drag(find.byKey(sheetHandleKey), const Offset(0, 300));
      await tester.pump();
      expect(find.text('Fix the flaky check'), findsNothing);
    });

    testWidgets('a swipe on the body scrolls and does not close the sheet', (
      tester,
    ) async {
      final body = Column(
        children: [for (var i = 0; i < 60; i++) Text('Ask line $i')],
      );
      await openFull(tester, body: body);
      final scrollable = tester.state<ScrollableState>(
        find.byType(Scrollable).last,
      );
      expect(scrollable.position.pixels, 0);
      await tester.drag(find.text('Ask line 1'), const Offset(0, -300));
      await tester.pump();
      expect(find.text('Fix the flaky check'), findsOneWidget);
      expect(scrollable.position.pixels, greaterThan(0));
      expect(tester.takeException(), isNull);
    });

    testWidgets('the close button is always present', (tester) async {
      final body = Column(
        children: [for (var i = 0; i < 60; i++) Text('Ask line $i')],
      );
      await openFull(tester, body: body);
      expect(tester.widget<IconBtn>(find.byType(IconBtn)).tooltip, 'Close');
      await tester.drag(find.text('Ask line 1'), const Offset(0, -400));
      await tester.pump();
      expect(tester.widget<IconBtn>(find.byType(IconBtn)).tooltip, 'Close');
      await tester.tap(find.byType(IconBtn));
      await tester.pump();
      expect(find.text('Fix the flaky check'), findsNothing);
    });
  });

  group('fullHeightWide', () {
    Future<void> openWide(
      WidgetTester tester, {
      double width = 1200,
      double height = 800,
      Widget? body,
    }) async {
      await pumpKit(
        tester,
        Builder(
          builder: (context) => Btn(
            'Open',
            onTap: () => Sheet.show<void>(
              context,
              Sheet(
                title: 'Review',
                fullHeightWide: true,
                child: body ?? const Text('Short body'),
              ),
            ),
          ),
        ),
        width: width,
        height: height,
      );
      await tester.tap(find.text('Open'));
      await tester.pumpAndSettle();
    }

    testWidgets('a fullHeightWide sheet keeps its height for short and long '
        'content', (tester) async {
      await openWide(tester);
      final short = tester.getRect(find.byType(Sheet));
      expect(short.height, closeTo(800 - 2 * Space.s24, 2));
      expect(short.width, Layout.reading);
      expect(tester.takeException(), isNull);

      await tester.tap(find.byType(IconBtn));
      await tester.pumpAndSettle();
      await openWide(
        tester,
        body: Column(
          children: [for (var i = 0; i < 60; i++) Text('Ask line $i')],
        ),
      );
      final long = tester.getRect(find.byType(Sheet));
      expect(long.height, closeTo(short.height, 2));
      expect(long.width, closeTo(short.width, 2));
      expect(tester.takeException(), isNull);
    });

    testWidgets('a fullHeightWide sheet changes nothing below narrow', (
      tester,
    ) async {
      await openWide(tester, width: 390);
      expect(find.byKey(sheetHandleKey), findsNothing);
      final rect = tester.getRect(find.byType(Sheet));
      expect(rect.width, closeTo(390, 2));
      expect(rect.bottom, closeTo(800, 2));
      expect(rect.height, lessThan(800 - Space.s32));
      expect(tester.takeException(), isNull);
    });

    testWidgets('a fullHeightWide sheet bounds an Expanded body', (
      tester,
    ) async {
      await pumpKit(
        tester,
        Builder(
          builder: (context) => Btn(
            'Open',
            onTap: () => Sheet.show<void>(
              context,
              const Sheet(
                title: 'Review',
                fullHeightWide: true,
                scrollable: false,
                child: Column(
                  children: [Expanded(child: Text('The reading column'))],
                ),
              ),
            ),
          ),
        ),
        width: 1200,
        height: 800,
      );
      await tester.tap(find.text('Open'));
      await tester.pumpAndSettle();
      final rect = tester.getRect(find.byType(Sheet));
      expect(rect.height, closeTo(800 - 2 * Space.s24, 2));
      expect(tester.takeException(), isNull);
    });

    testWidgets('a fullHeightWide sheet fills the window at exactly narrow', (
      tester,
    ) async {
      await openWide(tester, width: Layout.narrow);
      final rect = tester.getRect(find.byType(Sheet));
      expect(rect.height, closeTo(800 - 2 * Space.s24, 2));
      expect(tester.takeException(), isNull);
    });
  });

  group('showLive', () {
    // A sheet is a route of the navigator, outside the subtree of the screen
    // that opened it. These tests change the thing it is about while it is
    // open, which is how a person sees a sheet go stale.
    Future<ValueNotifier<String>> openLive(
      WidgetTester tester, {
      double width = 1200,
    }) async {
      final state = ValueNotifier('ready');
      addTearDown(state.dispose);
      await pumpKit(
        tester,
        Builder(
          builder: (context) => Btn(
            'Open',
            onTap: () => Sheet.showLive<void>(
              context,
              listenable: state,
              build: (context) => Sheet(
                title: 'Order ${state.value}',
                actions: [
                  if (state.value == 'ready')
                    Btn.primary('Merge and complete', onTap: () {}),
                ],
                child: Text('The order is ${state.value}'),
              ),
            ),
          ),
        ),
        width: width,
        height: 800,
      );
      await tester.tap(find.text('Open'));
      await tester.pumpAndSettle();
      return state;
    }

    testWidgets('its title, content and actions follow the thing', (
      tester,
    ) async {
      final state = await openLive(tester);
      expect(find.text('The order is ready'), findsOneWidget);
      expect(find.text('Merge and complete'), findsOneWidget);

      state.value = 'closed';
      await tester.pump();

      expect(find.text('The order is closed'), findsOneWidget);
      expect(find.text('Order closed'), findsOneWidget);
      expect(find.text('The order is ready'), findsNothing);
      expect(find.text('Merge and complete'), findsNothing);
      expect(find.byType(Sheet), findsOneWidget);
    });

    testWidgets('it keeps its frame, width and place on a narrow window', (
      tester,
    ) async {
      final state = await openLive(tester, width: 390);
      final before = tester.getRect(find.byType(Sheet));
      state.value = 'closed';
      await tester.pump();
      final after = tester.getRect(find.byType(Sheet));
      expect(after.left, before.left);
      expect(after.right, before.right);
      expect(after.bottom, closeTo(800, 2));
    });

    testWidgets('what is typed in it survives a change', (tester) async {
      final state = ValueNotifier('ready');
      addTearDown(state.dispose);
      final controller = TextEditingController();
      addTearDown(controller.dispose);
      await pumpKit(
        tester,
        Builder(
          builder: (context) => Btn(
            'Open',
            onTap: () => Sheet.showLive<void>(
              context,
              listenable: state,
              build: (context) => Sheet(
                title: 'Order',
                child: Field(label: 'Your answer', controller: controller),
              ),
            ),
          ),
        ),
        width: 1200,
        height: 800,
      );
      await tester.tap(find.text('Open'));
      await tester.pump();
      await tester.enterText(find.byType(EditableText), 'keep this');
      state.value = 'closed';
      await tester.pump();
      expect(controller.text, 'keep this');
      expect(find.text('keep this'), findsOneWidget);
    });
  });
}
