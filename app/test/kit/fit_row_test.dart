import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  Widget cell(String name, [double width = 60]) =>
      SizedBox(width: width, height: 20, child: Text(name));

  Widget row(
    double width, {
    Widget? lead,
    Widget? more,
    int? maxShown,
    ValueChanged<int>? onFit,
  }) => SizedBox(
    width: width,
    child: FitRow(
      gap: 8,
      lead: lead,
      more: more,
      maxShown: maxShown,
      onFit: onFit,
      items: [cell('one'), cell('two'), cell('three')],
    ),
  );

  testWidgets('draws the children that fit, in order, and no half of one', (
    tester,
  ) async {
    int? shown;
    await pumpKit(tester, row(150, onFit: (count) => shown = count));
    expect(shown, 2);
    expect(find.text('one'), findsOneWidget);
    expect(find.text('two'), findsOneWidget);
    expect(find.text('three'), findsNothing);
    expect(tester.takeException(), isNull);
  });

  testWidgets('keeps its lead, narrowed, and room for more', (tester) async {
    await pumpKit(
      tester,
      row(100, lead: cell('lead', 400), more: cell('more', 20)),
    );
    expect(find.text('lead'), findsOneWidget);
    expect(find.text('one'), findsNothing);

    await pumpKit(tester, row(100, more: cell('more', 20)));
    expect(find.text('one'), findsOneWidget);
    expect(find.text('more'), findsOneWidget);

    await pumpKit(tester, row(400, more: cell('more', 20)));
    expect(find.text('three'), findsOneWidget);
    expect(find.text('more'), findsNothing);
  });

  testWidgets('draws no more than maxShown', (tester) async {
    await pumpKit(tester, row(400, maxShown: 1));
    expect(find.text('one'), findsOneWidget);
    expect(find.text('two'), findsNothing);
  });
}
