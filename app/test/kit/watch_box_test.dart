import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/kit/press.dart';

import '../support/kit.dart';

void main() {
  Future<void> pump(
    WidgetTester tester, {
    bool open = false,
    String? question,
    String title = 'Factory watch',
    String line = 'Watching 13 items',
    VoidCallback? onTap,
    VoidCallback? onToggle,
    Widget? child,
    double width = Layout.workList,
  }) => pumpKit(
    tester,
    SizedBox(
      width: width,
      child: WatchBox(
        title: title,
        line: line,
        question: question,
        open: open,
        onTap: onTap,
        onToggle: onToggle,
        child: child,
      ),
    ),
    width: width + 32,
    height: 400,
  );

  testWidgets('the title and the arrow act apart from each other', (
    tester,
  ) async {
    var opened = 0;
    var toggled = 0;
    await pump(tester, onTap: () => opened++, onToggle: () => toggled++);
    await tester.tap(find.text('Factory watch'));
    expect(opened, 1);
    expect(toggled, 0);

    await tester.tap(find.byIcon(Glyphs.chevron_down));
    expect(opened, 1);
    expect(toggled, 1);
  });

  testWidgets('the arrow says whether it is open to a screen reader', (
    tester,
  ) async {
    var open = false;
    await pump(tester, open: open);
    expect(find.byIcon(Glyphs.chevron_down), findsOneWidget);
    expect(
      hasTip(tester, find.byIcon(Glyphs.chevron_down), 'Show updates'),
      isTrue,
    );
    expect(
      find.byWidgetPredicate(
        (widget) => widget is Press && widget.semanticLabel == 'Show updates',
      ),
      findsOneWidget,
    );
    expect(find.text('The answers'), findsNothing);

    open = true;
    await pump(tester, open: open, child: const Text('The answers'));
    expect(find.byIcon(Glyphs.chevron_up), findsOneWidget);
    expect(
      hasTip(tester, find.byIcon(Glyphs.chevron_up), 'Hide updates'),
      isTrue,
    );
    expect(
      find.byWidgetPredicate(
        (widget) => widget is Press && widget.semanticLabel == 'Hide updates',
      ),
      findsOneWidget,
    );
    expect(find.text('The answers'), findsOneWidget);
  });

  testWidgets(
    'a long line is cut and a long title never pushes the arrow out',
    (tester) async {
      const width = 220.0;
      await pump(
        tester,
        width: width - 32,
        title: 'Factory watch with a title far too long for any list column',
        line:
            'A line that keeps going and going far past the width of the '
            'column it stands in, so it has to be cut.',
        onTap: () {},
        onToggle: () {},
      );
      expect(tester.takeException(), isNull);
      final arrow = tester.getRect(find.byIcon(Glyphs.chevron_down));
      expect(arrow.right, lessThanOrEqualTo(width - 16));
    },
  );

  testWidgets('the border is attention while there is a question', (
    tester,
  ) async {
    final e = tokens();
    await pump(tester, onTap: () {}, onToggle: () {});
    expect(
      borderColour(decorationUnder(tester, find.byType(Surface))),
      e.border,
    );

    await pump(
      tester,
      question: 'Which of two items should go first?',
      onTap: () {},
      onToggle: () {},
    );
    expect(
      borderColour(decorationUnder(tester, find.byType(Surface))),
      e.attention,
    );
    expect(find.text('Which of two items should go first?'), findsOneWidget);
  });
}
