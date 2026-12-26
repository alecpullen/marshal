import 'package:flutter/services.dart';
import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  final picked = <String>[];

  Widget menu() => Menu(
    choices: [
      MenuChoice(
        'Investigate only',
        'Report the cause, change nothing',
        onSelect: () => picked.add('investigate'),
      ),
      MenuChoice(
        'Fix with a note',
        'Tell the worker what you suspect',
        onSelect: () => picked.add('note'),
      ),
    ],
    anchor: (context, toggle) => IconBtn(
      Glyphs.chevron_down,
      tooltip: 'Other ways to send this',
      onTap: toggle,
    ),
  );

  setUp(picked.clear);

  testWidgets('closed until its anchor opens it', (tester) async {
    await pumpKit(tester, menu());
    expect(find.text('Investigate only'), findsNothing);
    await tester.tap(find.byType(IconBtn));
    await tester.pump();
    expect(find.text('Investigate only'), findsOneWidget);
    expect(find.text('Report the cause, change nothing'), findsOneWidget);
  });

  testWidgets('each item is a name and one line of explanation', (
    tester,
  ) async {
    await pumpKit(tester, menu());
    await tester.tap(find.byType(IconBtn));
    await tester.pump();
    final e = tokens();
    expect(styleOf(tester, 'Fix with a note').color, e.fg);
    expect(styleOf(tester, 'Tell the worker what you suspect').color, e.muted);
    expect(
      tester.getTopLeft(find.text('Investigate only')).dy,
      greaterThan(tester.getBottomLeft(find.byType(IconBtn)).dy),
      reason: 'it opens under its anchor',
    );
  });

  testWidgets('entries line up at the start on a touch layout', (tester) async {
    await pumpKit(tester, menu(), width: 390, height: 844);
    await tester.tap(find.byType(IconBtn));
    await tester.pump();
    final left = tester.getTopLeft(find.text('Investigate only')).dx;
    for (final words in [
      'Report the cause, change nothing',
      'Fix with a note',
      'Tell the worker what you suspect',
    ]) {
      expect(tester.getTopLeft(find.text(words)).dx, left, reason: words);
    }
  });

  testWidgets('a disabled choice says why and does nothing', (tester) async {
    await pumpKit(
      tester,
      Menu(
        choices: const [
          MenuChoice('Stop the work', 'sam holds this item', onSelect: null),
        ],
        anchor: (context, toggle) =>
            IconBtn(Glyphs.ellipsis, tooltip: 'More actions', onTap: toggle),
      ),
    );
    await tester.tap(find.byType(IconBtn));
    await tester.pump();
    final e = tokens();
    expect(styleOf(tester, 'Stop the work').color, e.muted);
    expect(find.text('sam holds this item'), findsOneWidget);
    await tester.tap(find.text('Stop the work'));
    await tester.pump();
    expect(find.text('Stop the work'), findsOneWidget);
  });

  testWidgets('a choice acts and closes the menu', (tester) async {
    await pumpKit(tester, menu());
    await tester.tap(find.byType(IconBtn));
    await tester.pump();
    await tester.tap(find.text('Fix with a note'));
    await tester.pump();
    expect(picked, ['note']);
    expect(find.text('Fix with a note'), findsNothing);
  });

  testWidgets('Escape and a click outside close it without a choice', (
    tester,
  ) async {
    await pumpKit(tester, menu());
    await tester.tap(find.byType(IconBtn));
    // The popover takes focus on the frame after it opens.
    await tester.pump();
    await tester.pump();
    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await tester.pump();
    expect(find.text('Investigate only'), findsNothing);

    await tester.tap(find.byType(IconBtn));
    await tester.pump();
    await tester.tapAt(const Offset(700, 500));
    await tester.pump();
    expect(find.text('Investigate only'), findsNothing);
    expect(picked, isEmpty);
  });

  testWidgets('the current choice is marked and a footer says what changes', (
    tester,
  ) async {
    await pumpKit(
      tester,
      Menu(
        choices: [
          MenuChoice(
            'Opus 5.6',
            'Most capable',
            onSelect: () {},
            selected: true,
          ),
          MenuChoice('Sonnet 5', 'Balanced', onSelect: () {}),
        ],
        footer: 'Applies from your next message',
        anchor: (context, toggle) =>
            IconBtn(Glyphs.chevron_down, tooltip: 'Model', onTap: toggle),
      ),
    );
    await tester.tap(find.byType(IconBtn));
    await tester.pump();
    expect(find.byIcon(Glyphs.checkmark), findsOneWidget);
    expect(find.text('Applies from your next message'), findsOneWidget);
  });

  testWidgets('a long list scrolls within the menu', (tester) async {
    await pumpKit(
      tester,
      Menu(
        choices: [
          for (var i = 0; i < 30; i++)
            MenuChoice(
              'Model $i',
              'provider $i',
              onSelect: () => picked.add('$i'),
            ),
        ],
        anchor: (context, toggle) =>
            IconBtn(Glyphs.chevron_down, tooltip: 'Model', onTap: toggle),
      ),
      width: 390,
      height: 400,
    );
    await tester.tap(find.byType(IconBtn));
    await tester.pump();
    expect(find.text('Model 0').hitTestable(), findsOneWidget);
    expect(find.text('Model 29').hitTestable(), findsNothing);
    expect(tester.takeException(), isNull);

    await tester.drag(
      find.byType(SingleChildScrollView),
      const Offset(0, -2000),
    );
    await tester.pumpAndSettle();
    expect(find.text('Model 29').hitTestable(), findsOneWidget);
    await tester.tap(find.text('Model 29'));
    await tester.pump();
    expect(picked, ['29']);
  });

  testWidgets('near the right edge it stays on screen', (tester) async {
    await pumpKit(
      tester,
      Align(alignment: Alignment.topRight, child: menu()),
      width: 390,
    );
    await tester.tap(find.byType(IconBtn));
    await tester.pump();
    expect(
      tester.getTopRight(find.text('Investigate only')).dx,
      lessThanOrEqualTo(390),
    );
    final popover = tester.getRect(
      find
          .descendant(
            of: find.byType(Appear),
            matching: find.byType(DecoratedBox),
          )
          .first,
    );
    expect(popover.right, moreOrLessEquals(390 - Space.s8, epsilon: 0.5));
    expect(tester.takeException(), isNull);
  });

  testWidgets('near the left edge it keeps its gap', (tester) async {
    await pumpKit(
      tester,
      Transform.translate(offset: const Offset(-16, -16), child: menu()),
      width: 390,
    );
    await tester.tap(find.byType(IconBtn));
    await tester.pump();
    final popover = tester.getRect(
      find
          .descendant(
            of: find.byType(Appear),
            matching: find.byType(DecoratedBox),
          )
          .first,
    );
    expect(popover.left, moreOrLessEquals(Space.s8, epsilon: 0.5));
  });

  testWidgets('a choice that opens a page is under a line and in accent', (
    tester,
  ) async {
    await pumpKit(
      tester,
      Menu(
        choices: [
          MenuChoice('Investigate only', 'Report the cause', onSelect: () {}),
          MenuChoice.place('Change the order', onSelect: () {}),
        ],
        anchor: (context, toggle) =>
            IconBtn(Glyphs.ellipsis, tooltip: 'More actions', onTap: toggle),
      ),
    );
    await tester.tap(find.byType(IconBtn));
    await tester.pump();
    expect(find.byType(Hairline), findsOneWidget);
    expect(styleOf(tester, 'Change the order').color, tokens().accent);
  });
}
