import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  Future<void> pump(
    WidgetTester tester, {
    required VoidCallback onStart,
    String identity = 'a',
    String? busy,
  }) => pumpKit(
    tester,
    SizedBox(
      width: 640,
      child: PlansCard(
        identity: identity,
        title: '2 plans ready',
        busy: busy,
        actions: [AskAction('Start', primary: true, onTap: onStart)],
      ),
    ),
  );

  testWidgets('presses are ignored until the card has settled', (t) async {
    var pressed = 0;
    await pump(t, onStart: () => pressed++);

    await t.tap(find.text('Start'));
    expect(pressed, 0);

    await t.pump(PlansCard.settle);
    await t.tap(find.text('Start'));
    expect(pressed, 1);
  });

  testWidgets('a changed identity settles again', (t) async {
    var pressed = 0;
    await pump(t, onStart: () => pressed++);
    await t.pump(PlansCard.settle);

    await pump(t, onStart: () => pressed++, identity: 'b');
    await t.tap(find.text('Start'));

    expect(pressed, 0);
    await t.pump(PlansCard.settle);
  });

  testWidgets('the keyboard does not follow onto the card that replaces one', (
    t,
  ) async {
    var pressed = 0;
    await pump(t, onStart: () => pressed++);
    await t.pump(PlansCard.settle);
    Focus.of(t.element(find.text('Start'))).requestFocus();
    await t.pump();

    await pump(t, onStart: () => pressed++, identity: 'b');
    await t.pump(PlansCard.settle);
    await t.sendKeyEvent(LogicalKeyboardKey.enter);

    expect(pressed, 0);
  });

  testWidgets('a held key presses once', (t) async {
    var pressed = 0;
    await pump(t, onStart: () => pressed++);
    await t.pump(PlansCard.settle);
    Focus.of(t.element(find.text('Start'))).requestFocus();
    await t.pump();

    await t.sendKeyDownEvent(LogicalKeyboardKey.enter);
    await t.sendKeyRepeatEvent(LogicalKeyboardKey.enter);
    await t.sendKeyUpEvent(LogicalKeyboardKey.enter);

    expect(pressed, 1);
  });

  testWidgets('busy stands where the buttons were', (t) async {
    await pump(t, onStart: () {}, busy: 'Starting…');

    expect(find.text('Starting…'), findsOneWidget);
    expect(find.text('Start'), findsNothing);
    await t.pump(PlansCard.settle);
  });
}
