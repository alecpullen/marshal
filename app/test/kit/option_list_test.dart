import 'dart:ui' show Tristate;

import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  const options = [
    OptionItem('Use the existing sign-in', description: 'Keep the token.'),
    OptionItem('Add a second sign-in', description: 'Ask for a fresh token.'),
  ];

  testWidgets('draws each label and description in full', (tester) async {
    const longLabel =
        'Keep the saved token for this host, and ask for a new one only '
        'when the old one is refused';
    const longDescription =
        'A saved token that the server rejects is cleared so the next run '
        'asks for one instead of failing the same way again.';
    await pumpKit(
      tester,
      const SizedBox(
        width: 320,
        child: OptionList(
          options: [
            OptionItem(longLabel, description: longDescription),
            OptionItem('A second answer', description: 'What it means.'),
          ],
          chosen: {},
        ),
      ),
      width: 320,
    );

    for (final text in [
      longLabel,
      longDescription,
      'A second answer',
      'What it means.',
    ]) {
      final finder = find.text(text);
      expect(finder, findsOneWidget);
      final widget = tester.widget<Text>(finder);
      expect(widget.maxLines, isNull);
      expect(widget.overflow, isNot(TextOverflow.ellipsis));
      expect(tester.takeException(), isNull);
    }
  });

  testWidgets('pressing a row reports its index', (tester) async {
    final chosen = <int>[];
    await pumpKit(
      tester,
      SizedBox(
        width: 400,
        child: OptionList(
          options: options,
          chosen: const {},
          onChoose: chosen.add,
        ),
      ),
    );

    await tester.tap(find.text('Add a second sign-in'));
    await tester.pump();
    expect(chosen, [1]);
  });

  testWidgets('space chooses the focused row', (tester) async {
    final chosen = <int>[];
    await pumpKit(
      tester,
      SizedBox(
        width: 400,
        child: OptionList(
          options: options,
          chosen: const {},
          onChoose: chosen.add,
        ),
      ),
    );

    await tester.sendKeyEvent(LogicalKeyboardKey.tab);
    await tester.pump();
    await tester.sendKeyEvent(LogicalKeyboardKey.space);
    await tester.pump();
    expect(chosen, [0]);
  });

  testWidgets('a chosen row says it is chosen', (tester) async {
    final handle = tester.ensureSemantics();
    await pumpKit(
      tester,
      SizedBox(
        width: 400,
        child: OptionList(options: options, chosen: const {1}, onChoose: _noop),
      ),
    );

    final semantics = tester.getSemantics(find.text('Add a second sign-in'));
    expect(semantics.label, 'Add a second sign-in. Ask for a fresh token.');
    expect(semantics.flagsCollection.isSelected, Tristate.isTrue);
    expect(semantics.flagsCollection.isButton, isTrue);
    expect(semantics.flagsCollection.isInMutuallyExclusiveGroup, isTrue);

    final first = tester.getSemantics(find.text('Use the existing sign-in'));
    expect(first.label, 'Use the existing sign-in. Keep the token.');
    expect(first.flagsCollection.isSelected, Tristate.isFalse);
    handle.dispose();
  });

  testWidgets('several choices are not exclusive', (tester) async {
    final handle = tester.ensureSemantics();
    await pumpKit(
      tester,
      const SizedBox(
        width: 400,
        child: OptionList(
          options: options,
          chosen: {0, 1},
          several: true,
          onChoose: _noop,
        ),
      ),
    );

    final row = tester.getSemantics(find.text('Add a second sign-in'));
    expect(row.flagsCollection.isSelected, Tristate.isTrue);
    expect(row.flagsCollection.isInMutuallyExclusiveGroup, isFalse);
    final first = tester.getSemantics(find.text('Use the existing sign-in'));
    expect(first.flagsCollection.isSelected, Tristate.isTrue);
    handle.dispose();
  });

  testWidgets('a blank description draws no second line', (tester) async {
    final handle = tester.ensureSemantics();
    await pumpKit(
      tester,
      const SizedBox(
        width: 400,
        child: OptionList(
          options: [OptionItem('Only the label', description: '   ')],
          chosen: {},
          onChoose: _noop,
        ),
      ),
    );

    expect(find.text('Only the label'), findsOneWidget);
    expect(find.byType(Text), findsOneWidget);
    final semantics = tester.getSemantics(find.text('Only the label'));
    expect(semantics.label, 'Only the label');
    handle.dispose();
  });

  testWidgets('without onChoose no row can be pressed', (tester) async {
    final handle = tester.ensureSemantics();
    await pumpKit(
      tester,
      const SizedBox(
        width: 400,
        child: OptionList(options: options, chosen: {}),
      ),
    );

    await tester.tap(find.text('Use the existing sign-in'));
    await tester.pump();
    await tester.sendKeyEvent(LogicalKeyboardKey.tab);
    await tester.sendKeyEvent(LogicalKeyboardKey.space);
    await tester.pump();
    final semantics = tester.getSemantics(
      find.text('Use the existing sign-in'),
    );
    expect(semantics.flagsCollection.isEnabled, Tristate.isFalse);
    handle.dispose();
  });
}

void _noop(int _) {}
