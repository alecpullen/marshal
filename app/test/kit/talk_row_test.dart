import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/kit/press.dart';

import '../support/kit.dart';

void main() {
  Future<void> pump(
    WidgetTester tester, {
    VoidCallback? onTap,
    VoidCallback? onToggle,
    bool? open,
    Widget? detail,
    IconData? icon,
    List<MenuChoice>? choices,
  }) => pumpKit(
    tester,
    SizedBox(
      width: Layout.workList,
      child: TalkRow(
        title: 'Export to CSV',
        line: 'Which columns should it have?',
        status: Status.needsYou,
        statusWord: 'Needs you',
        icon: icon,
        age: '2m',
        ageTip: '2026-11-17 11:52',
        open: open,
        onToggle: onToggle,
        detail: detail,
        onTap: onTap,
        choices: choices,
      ),
    ),
  );

  testWidgets('it shows the dot, the title, the age and the line', (
    tester,
  ) async {
    await pump(tester);
    expect(tester.widget<Dot>(find.byType(Dot)).status, Status.needsYou);
    expect(find.text('Export to CSV'), findsOneWidget);
    expect(find.text('Which columns should it have?'), findsOneWidget);
    expect(find.text('2m'), findsOneWidget);
  });

  testWidgets('an icon stands in for the dot', (tester) async {
    await pump(tester, icon: Glyphs.hexagon);
    expect(find.byType(Dot), findsNothing);
    expect(find.byIcon(Glyphs.hexagon), findsOneWidget);
  });

  testWidgets('a tap opens it', (tester) async {
    var opened = 0;
    await pump(tester, onTap: () => opened++);
    await tester.tap(find.text('Export to CSV'));
    expect(opened, 1);
  });

  testWidgets('a long press opens its menu', (tester) async {
    await pump(
      tester,
      onTap: () {},
      choices: [MenuChoice('Rename', 'Change its title', onSelect: () {})],
    );
    await tester.longPress(find.text('Export to CSV'));
    await tester.pumpAndSettle();
    expect(find.text('Rename'), findsOneWidget);
  });

  testWidgets('a row without open draws no arrow', (tester) async {
    await pump(tester, onTap: () {});
    expect(find.byIcon(Glyphs.chevron_down), findsNothing);
    expect(find.byIcon(Glyphs.chevron_up), findsNothing);
  });

  testWidgets('the arrow opens the row and does not open the thread', (
    tester,
  ) async {
    var opened = 0;
    var toggled = 0;
    await pump(
      tester,
      open: false,
      onTap: () => opened++,
      onToggle: () => toggled++,
    );
    await tester.tap(find.byIcon(Glyphs.chevron_down));
    expect(toggled, 1);
    expect(opened, 0);

    await tester.tap(find.text('Export to CSV'));
    expect(opened, 1);
    expect(toggled, 1);
  });

  testWidgets(
    'a press inside the detail opens neither the row nor the thread',
    (tester) async {
      var opened = 0;
      var toggled = 0;
      await pump(
        tester,
        open: true,
        onTap: () => opened++,
        onToggle: () => toggled++,
        detail: Btn('Yes, all of them', expand: true, onTap: () {}),
      );
      expect(find.text('Yes, all of them'), findsOneWidget);
      await tester.tap(find.text('Yes, all of them'));
      expect(opened, 0);
      expect(toggled, 0);
    },
  );

  testWidgets('the arrow says whether the row is open to a screen reader', (
    tester,
  ) async {
    await pump(tester, open: false, onTap: () {}, onToggle: () {});
    expect(find.byIcon(Glyphs.chevron_down), findsOneWidget);
    expect(
      hasTip(tester, find.byIcon(Glyphs.chevron_down), 'Answer here'),
      isTrue,
    );
    expect(
      find.byWidgetPredicate(
        (widget) => widget is Press && widget.semanticLabel == 'Answer here',
      ),
      findsOneWidget,
    );

    await pump(
      tester,
      open: true,
      onTap: () {},
      onToggle: () {},
      detail: const Text('The answers'),
    );
    expect(find.text('The answers'), findsOneWidget);
    expect(find.byIcon(Glyphs.chevron_up), findsOneWidget);
    expect(hasTip(tester, find.byIcon(Glyphs.chevron_up), 'Close'), isTrue);
    expect(
      find.byWidgetPredicate(
        (widget) => widget is Press && widget.semanticLabel == 'Close',
      ),
      findsOneWidget,
    );
  });

  testWidgets('a closed row shows no detail', (tester) async {
    await pump(
      tester,
      open: false,
      onTap: () {},
      onToggle: () {},
      detail: const Text('The answers'),
    );
    expect(find.text('The answers'), findsNothing);
  });
}
