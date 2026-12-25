import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  final e = tokens();

  testWidgets('says what it folds, and whether it is shown', (tester) async {
    var taps = 0;
    await pumpKit(
      tester,
      WorkLine(
        words: 'Worked for 13 min · 4 steps',
        open: false,
        onTap: () => taps++,
      ),
    );
    expect(find.text('Show'), findsOneWidget);
    await tester.tap(find.text('Show'));
    expect(taps, 1);

    await pumpKit(
      tester,
      WorkLine(words: 'Worked for 13 min', open: true, onTap: () {}),
    );
    expect(find.text('Hide'), findsOneWidget);
  });

  testWidgets('a failure inside is counted on it, in err', (tester) async {
    await pumpKit(
      tester,
      WorkLine(
        words: 'Worked for 2 min',
        failed: '2 commands failed',
        open: false,
        onTap: () {},
      ),
    );
    final text = tester.widget<Text>(find.textContaining('2 commands failed'));
    final span = text.textSpan! as TextSpan;
    expect((span.children!.single as TextSpan).style!.color, e.err);
  });

  testWidgets('a quiet one has no rules and no Show, and still opens', (
    tester,
  ) async {
    var taps = 0;
    await pumpKit(
      tester,
      WorkLine(
        quiet: true,
        words: 'Worked for 13 min',
        open: false,
        onTap: () => taps++,
      ),
    );
    expect(find.text('Show'), findsNothing);
    expect(decorationUnder(tester, find.byType(WorkLine)).border, isNull);
    await tester.tap(find.textContaining('Worked for 13 min'));
    expect(taps, 1);
  });
}
