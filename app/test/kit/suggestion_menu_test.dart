import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  final chosen = <int>[];
  final moved = <int>[];
  var cancelled = 0;

  Widget menu({List<Suggestion>? items}) => SuggestionMenu(
    items:
        items ??
        const [
          Suggestion(title: '/help', detail: 'Show the commands'),
          Suggestion(title: '/review', detail: 'Review the working diff'),
        ],
    selected: 0,
    onChoose: chosen.add,
    onMove: moved.add,
    onCancel: () => cancelled++,
  );

  setUp(() {
    chosen.clear();
    moved.clear();
    cancelled = 0;
  });

  testWidgets('draws a title and its detail for each suggestion', (
    tester,
  ) async {
    await pumpKit(tester, menu());
    expect(find.text('/help'), findsOneWidget);
    expect(find.text('Show the commands'), findsOneWidget);
    expect(find.text('/review'), findsOneWidget);
    expect(find.text('Review the working diff'), findsOneWidget);
  });

  testWidgets('arrows move the selection and wrap at the ends', (tester) async {
    await pumpKit(
      tester,
      menu(
        items: const [
          Suggestion(title: '/help', detail: 'Show the commands'),
          Suggestion(title: '/review', detail: 'Review the working diff'),
          Suggestion(title: '/model', detail: 'Change the model'),
        ],
      ),
    );
    await tester.sendKeyEvent(LogicalKeyboardKey.arrowDown);
    await tester.pump();
    expect(moved, [1]);

    // Up from the first row wraps to the last, and the caller is told the index
    // to select rather than the list moving anything itself.
    await tester.sendKeyEvent(LogicalKeyboardKey.arrowUp);
    await tester.pump();
    expect(moved, [1, 2]);
  });

  testWidgets('Enter chooses the selected row', (tester) async {
    await pumpKit(tester, menu());
    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await tester.pump();
    expect(chosen, [0]);
  });

  testWidgets('Escape closes it', (tester) async {
    await pumpKit(tester, menu());
    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await tester.pump();
    expect(cancelled, 1);
    expect(chosen, isEmpty);
  });

  testWidgets('an empty list says so', (tester) async {
    await pumpKit(tester, menu(items: const []));
    expect(find.text('No matches'), findsOneWidget);
    expect(find.text('/help'), findsNothing);
  });

  testWidgets('a list still being read says it is loading', (tester) async {
    await pumpKit(
      tester,
      SuggestionMenu(
        items: const [],
        selected: 0,
        loading: true,
        onChoose: (_) {},
      ),
    );
    // "No matches" is a fact about a list that was read; a list still being
    // read has not answered yet.
    expect(find.text('Loading…'), findsOneWidget);
    expect(find.text('No matches'), findsNothing);
  });

  testWidgets('the selected row stays visible when the list scrolls', (
    tester,
  ) async {
    final items = [
      for (var index = 0; index < 14; index++)
        Suggestion(title: '/cmd$index', detail: 'Command $index'),
    ];
    var selected = 0;
    await pumpKit(
      tester,
      StatefulBuilder(
        builder: (context, setState) => SuggestionMenu(
          items: items,
          selected: selected,
          onChoose: (_) {},
          onMove: (index) => setState(() => selected = index),
        ),
      ),
    );

    // Thirteen arrow-downs select the last row, which starts below the fold.
    for (var index = 0; index < 13; index++) {
      await tester.sendKeyEvent(LogicalKeyboardKey.arrowDown);
      await tester.pump();
    }
    await tester.pumpAndSettle();
    expect(selected, 13);

    final viewport = tester.getRect(find.byType(SingleChildScrollView));
    final row = tester.getRect(find.text('/cmd13'));
    expect(
      row.top,
      greaterThanOrEqualTo(viewport.top - 0.5),
      reason: 'the selected row scrolled out of the top of the list',
    );
    expect(
      row.bottom,
      lessThanOrEqualTo(viewport.bottom + 0.5),
      reason: 'the selected row scrolled out of the bottom of the list',
    );
  });

  testWidgets('the selected row takes the selection fill', (tester) async {
    await pumpKit(tester, menu());
    final decorations = decorationsUnder(tester, find.byType(SuggestionMenu));
    final selected = decorations.firstWhere(
      (d) => d.color == tokens().selected,
      orElse: () => throw TestFailure('no row was filled with `selected`'),
    );
    expect(selected.color, tokens().selected);
  });

  testWidgets('a tap chooses the row it lands on', (tester) async {
    await pumpKit(tester, menu());
    await tester.tap(find.text('/review'));
    await tester.pump();
    expect(chosen, [1]);
  });
}
