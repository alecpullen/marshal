import 'package:flutter/services.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  final ran = <String>[];
  var closed = 0;

  Widget palette() => SizedBox(
    width: 800,
    height: 600,
    child: CommandPalette(
      entries: [
        PaletteEntry(
          'Open pull request',
          subtitle: 'The forge review',
          group: 'Places',
          shortcut: '⌘P',
          onRun: () => ran.add('open pull request'),
        ),
        PaletteEntry(
          'Open settings',
          subtitle: 'Hosts and providers',
          group: 'Places',
          onRun: () => ran.add('open settings'),
        ),
        PaletteEntry(
          'Start a worker',
          subtitle: 'Factory action',
          group: 'Actions',
          shortcut: '⌘N',
          onRun: () => ran.add('start a worker'),
        ),
      ],
      onClose: () => closed++,
    ),
  );

  setUp(() {
    ran.clear();
    closed = 0;
  });

  testWidgets('filters by every word', (tester) async {
    await pumpKit(tester, palette());
    expect(find.text('Open pull request'), findsOneWidget);
    expect(find.text('Open settings'), findsOneWidget);

    // Every word matches title or subtitle, case-insensitively, in any order.
    await tester.enterText(find.byType(EditableText), 'PULL open');
    await tester.pump();
    expect(find.text('Open pull request'), findsOneWidget);
    expect(find.text('Open settings'), findsNothing);
    expect(find.text('Start a worker'), findsNothing);

    // A word in the subtitle also matches.
    await tester.enterText(find.byType(EditableText), 'providers open');
    await tester.pump();
    expect(find.text('Open settings'), findsOneWidget);
    expect(find.text('Open pull request'), findsNothing);
  });

  testWidgets('results are grouped under their labels', (tester) async {
    await pumpKit(tester, palette());
    expect(find.text('Places'), findsOneWidget);
    expect(find.text('Actions'), findsOneWidget);
  });

  testWidgets('arrow keys move the selection', (tester) async {
    await pumpKit(tester, palette());
    await tester.sendKeyEvent(LogicalKeyboardKey.arrowDown);
    await tester.pump();
    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await tester.pump();
    expect(ran, ['open settings']);
    expect(closed, 1);
  });

  testWidgets('enter runs and closes', (tester) async {
    await pumpKit(tester, palette());
    await tester.sendKeyEvent(LogicalKeyboardKey.enter);
    await tester.pump();
    expect(ran, ['open pull request']);
    expect(closed, 1);
  });

  testWidgets('escape closes', (tester) async {
    await pumpKit(tester, palette());
    await tester.sendKeyEvent(LogicalKeyboardKey.escape);
    await tester.pump();
    expect(closed, 1);
    expect(ran, isEmpty);
  });

  testWidgets('no match shows "Nothing matches"', (tester) async {
    await pumpKit(tester, palette());
    await tester.enterText(find.byType(EditableText), 'zzzz');
    await tester.pump();
    expect(find.text('Nothing matches'), findsOneWidget);
    expect(find.text('Open pull request'), findsNothing);
  });
}
