import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  final e = tokens();

  testWidgets('the prompt reads at the reading role, right-aligned', (
    tester,
  ) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 500,
        child: TurnPrompt(text: 'Clean up the fixtures'),
      ),
    );
    final style = styleOf(tester, 'Clean up the fixtures');
    expect(style.fontSize, e.reading.fontSize);
    expect(style.height, e.reading.height);
    final align = tester.widget<Align>(
      find.descendant(
        of: find.byType(TurnPrompt),
        matching: find.byType(Align),
      ),
    );
    expect(align.alignment, Alignment.centerRight);
  });

  testWidgets('the person’s bubble is tinted, the agent’s outlined on card', (
    tester,
  ) async {
    await pumpKit(tester, const TurnPrompt(text: 'Hello'));
    final own = decorationUnder(tester, find.byType(TurnPrompt));
    expect(own.color, e.selected);
    expect(own.border, isNull);

    await pumpKit(tester, const AgentBubble(child: Text('Done')));
    final agent = decorationUnder(tester, find.byType(AgentBubble));
    expect(agent.color, e.card);
    expect(borderColour(agent), e.border);
  });

  testWidgets('a named prompt is a row on the left, with no bubble', (
    tester,
  ) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 500,
        child: TurnPrompt(text: 'Hello', speaker: 'You'),
      ),
    );
    expect(find.text('You'), findsOneWidget);
    expect(
      find.descendant(
        of: find.byType(TurnPrompt),
        matching: find.byType(DecoratedBox),
      ),
      findsNothing,
    );
  });

  testWidgets('a long bubble stops at its widest, and fits a phone', (
    tester,
  ) async {
    for (final width in const [Layout.reading, Layout.phone]) {
      await pumpKit(
        tester,
        SizedBox(
          width: width,
          child: AgentBubble(child: Text('word ' * 200)),
        ),
      );
      final bubble = tester.getSize(
        find
            .descendant(
              of: find.byType(AgentBubble),
              matching: find.byType(DecoratedBox),
            )
            .first,
      );
      expect(bubble.width, lessThanOrEqualTo(Layout.bubble));
      expect(bubble.width, greaterThan(width * .7));
      expect(tester.takeException(), isNull);
    }
  });

  testWidgets('two lines stay two lines', (tester) async {
    await pumpKit(tester, const TurnPrompt(text: 'one\ntwo'));
    expect(find.text('one\ntwo'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });
}
