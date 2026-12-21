import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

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
