import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  Future<void> pump(
    WidgetTester tester, {
    VoidCallback? onTap,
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
}
