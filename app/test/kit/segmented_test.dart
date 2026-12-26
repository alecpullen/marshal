import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  testWidgets('on a phone the chosen segment fills the outline', (
    tester,
  ) async {
    await pumpKit(
      tester,
      Segmented(
        labels: const ['Builds', 'Reviews'],
        index: 1,
        onChanged: (_) {},
      ),
      width: 390,
    );
    final selected = tester.getRect(
      find.byWidgetPredicate(
        (w) => w is Container && w.color == tokens().selected,
      ),
    );
    expect(
      selected.height,
      moreOrLessEquals(tester.getSize(find.byType(Segmented)).height),
    );
  });

  testWidgets('on a wide window it is one control high', (tester) async {
    await pumpKit(
      tester,
      Segmented(
        labels: const ['Builds', 'Reviews'],
        index: 0,
        onChanged: (_) {},
      ),
    );
    expect(tester.getSize(find.byType(Segmented)).height, Sizes.control);
  });

  testWidgets('choosing a segment answers its index', (tester) async {
    int? chosen;
    await pumpKit(
      tester,
      Segmented(
        labels: const ['Builds', 'Reviews'],
        index: 0,
        onChanged: (i) => chosen = i,
      ),
    );
    await tester.tap(find.text('Reviews'));
    await tester.pump();
    expect(chosen, 1);
  });
}
