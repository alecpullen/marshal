import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/kit/press.dart';

import '../support/kit.dart';

void main() {
  final e = tokens();

  testWidgets('draws a label and value per row', (tester) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 400,
        child: PropertyList(
          properties: [
            Property('Priority', '↑ Urgent · inherited from Urgent fix'),
            Property('Rounds', '1 of 3 used'),
          ],
        ),
      ),
    );
    expect(find.text('Priority'), findsOneWidget);
    expect(find.text('↑ Urgent · inherited from Urgent fix'), findsOneWidget);
    expect(find.text('Rounds'), findsOneWidget);
    expect(find.text('1 of 3 used'), findsOneWidget);
    expect(styleOf(tester, 'Priority').color, e.muted);
    expect(styleOf(tester, '1 of 3 used').color, e.fg);
  });

  testWidgets('a linked value calls onTap', (tester) async {
    var taps = 0;
    await pumpKit(
      tester,
      SizedBox(
        width: 400,
        child: PropertyList(
          properties: [Property('Priority', 'Urgent fix', onTap: () => taps++)],
        ),
      ),
    );
    final style = styleOf(tester, 'Urgent fix');
    expect(style.color, e.accent);
    expect(style.decoration, TextDecoration.underline);
    await tester.tap(find.text('Urgent fix'));
    expect(taps, 1);
  });

  testWidgets('a linked value starts at the value column', (tester) async {
    for (final width in [390.0, 1440.0]) {
      await pumpKit(
        tester,
        SizedBox(
          width: 350,
          child: PropertyList(
            properties: [
              const Property('Plain', 'plain value'),
              Property('Linked', 'linked value', onTap: () {}),
            ],
          ),
        ),
        width: width,
      );
      final plainLeft = tester.getTopLeft(find.text('plain value')).dx;
      final linkedLeft = tester.getTopLeft(find.text('linked value')).dx;
      expect(
        linkedLeft,
        moreOrLessEquals(plainLeft, epsilon: 1),
        reason: 'a linked value starts where the other values start',
      );
    }
  });

  testWidgets('a linked value is centred on its label on a phone', (
    tester,
  ) async {
    await pumpKit(
      tester,
      SizedBox(
        width: 350,
        child: PropertyList(
          properties: [Property('Linked', 'linked value', onTap: () {})],
        ),
      ),
      width: 390,
    );
    final labelCenter = tester.getCenter(find.text('Linked')).dy;
    final valueCenter = tester.getCenter(find.text('linked value')).dy;
    expect(
      (labelCenter - valueCenter).abs(),
      lessThanOrEqualTo(1),
      reason: 'the label is centred on the target on a phone',
    );
    final target = tester.getSize(find.byType(Press));
    expect(target.height, greaterThanOrEqualTo(Sizes.touch));
  });

  testWidgets('mono values use the mono role', (tester) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 400,
        child: PropertyList(
          properties: [
            Property('Branch', 'agent/restack-rebase', mono: true),
            Property('Checks', '1 of 1 passed', tone: Status.ready),
          ],
        ),
      ),
    );
    expect(
      styleOf(tester, 'agent/restack-rebase').fontFamily,
      e.mono.fontFamily,
    );
    expect(styleOf(tester, '1 of 1 passed').color, e.ok);
  });
}
