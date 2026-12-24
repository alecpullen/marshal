import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

Widget _row(RowMove move) => RowMotion(
  move: move,
  child: const SizedBox(width: 200, height: 40, child: Text('row')),
);

double _height(WidgetTester tester) =>
    tester.getSize(find.byType(RowMotion)).height;

void main() {
  testWidgets('a leaving row closes up smoothly', (tester) async {
    await pumpKit(tester, _row(RowMove.rest));
    await pumpKit(tester, _row(RowMove.leaving));
    await tester.pump();
    await tester.pump(Motion.emphasized ~/ 2);

    expect(_height(tester), inExclusiveRange(0, 40));
    await tester.pumpAndSettle();
    expect(_height(tester), 0);
  });

  testWidgets('an arriving row opens from nothing', (tester) async {
    await pumpKit(tester, _row(RowMove.arriving));
    expect(_height(tester), 0);

    await tester.pumpAndSettle();
    expect(_height(tester), 40);
  });

  testWidgets('under reduced motion a row does not move', (tester) async {
    await pumpKit(tester, _row(RowMove.rest), reduceMotion: true);
    await pumpKit(tester, _row(RowMove.leaving), reduceMotion: true);
    await tester.pump();

    expect(_height(tester), 40);
    expect(tester.hasRunningAnimations, isFalse);
  });
}
