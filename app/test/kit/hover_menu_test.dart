import 'package:flutter/gestures.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  Widget row(List<MenuChoice>? choices) => HoverMenu(
    choices: choices,
    tooltip: 'Row actions',
    builder: (context, trailing) =>
        Row(children: [const Text('row'), trailing(const Text('6h'))]),
  );

  testWidgets('a secondary click opens the row\'s choices', (tester) async {
    var held = 0;
    await pumpKit(
      tester,
      row([MenuChoice('Hold', 'Keep it', onSelect: () => held++)]),
    );
    await tester.tap(find.text('row'), buttons: kSecondaryButton);
    await tester.pump();
    await tester.tap(find.text('Hold'));
    expect(held, 1);
  });

  testWidgets('with no choices the row is drawn as it is', (tester) async {
    await pumpKit(tester, row(null));
    expect(find.byTooltip('Row actions'), findsNothing);
    expect(find.text('6h'), findsOneWidget);
  });
}
