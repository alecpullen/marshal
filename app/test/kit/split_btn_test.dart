import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  late List<String> done;

  setUp(() => done = []);

  Future<void> pump(WidgetTester tester, {String? tooltip}) => pumpKit(
    tester,
    SplitBtn(
      label: tooltip == null ? 'New thread' : 'New',
      tooltip: tooltip,
      icon: Glyphs.plus,
      menuTooltip: 'What to start',
      onTap: () => done.add('main'),
      choices: [
        MenuChoice(
          'New agent',
          'A coding agent',
          onSelect: () => done.add('agent'),
        ),
      ],
    ),
  );

  testWidgets('the main part does its action and opens no menu', (
    tester,
  ) async {
    await pump(tester);
    await tester.tap(find.text('New thread'));
    await tester.pump();
    expect(done, ['main']);
    expect(find.text('A coding agent'), findsNothing);
  });

  testWidgets('the arrow opens the menu', (tester) async {
    await pump(tester);
    await tester.tap(find.byTooltip('What to start'));
    await tester.pump();
    expect(done, isEmpty);
    await tester.tap(find.text('New agent'));
    await tester.pump();
    expect(done, ['agent']);
  });

  testWidgets('a short label names its full action in a tooltip', (
    tester,
  ) async {
    await pump(tester, tooltip: 'New thread');
    expect(hasTip(tester, find.text('New'), 'New thread'), isTrue);
  });

  testWidgets('it is one control high', (tester) async {
    await pump(tester);
    expect(
      tester.getSize(find.byType(SplitBtn)).height,
      Sizes.control,
    );
  });
}
