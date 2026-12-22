import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  final e = tokens();

  testWidgets('a muted heading row and cells under it', (tester) async {
    await pumpKit(
      tester,
      SizedBox(
        width: 500,
        child: KitTable(
          columns: const [
            KitColumn('Role', flex: 2),
            KitColumn('Time', flex: 1, end: true),
          ],
          rows: [
            KitRow([
              Text('Implementer', style: e.body),
              Text('41m', style: e.mono),
            ]),
          ],
        ),
      ),
    );
    expect(find.text('Role'), findsOneWidget);
    expect(find.text('Time'), findsOneWidget);
    expect(styleOf(tester, 'Role').color, e.muted);
    expect(styleOf(tester, 'Role').fontSize, e.small.fontSize);
    expect(styleOf(tester, 'Implementer').color, e.fg);
    expect(styleOf(tester, '41m').fontFamily, Ember.monoFamily);
    expect(find.byType(Hairline), findsOneWidget);
  });

  testWidgets('an end column aligns to the right', (tester) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 500,
        child: KitTable(
          columns: [
            KitColumn('Role', flex: 2),
            KitColumn('Time', flex: 1, end: true),
          ],
          rows: [
            KitRow([
              Text('Implementer'),
              Text('41m'),
            ]),
          ],
        ),
      ),
    );
    expect(
      tester.getTopRight(find.text('41m')).dx,
      lessThanOrEqualTo(500 + 16 + 16),
    );
    expect(
      tester.getTopLeft(find.text('41m')).dx,
      greaterThan(tester.getTopLeft(find.text('Implementer')).dx),
    );
  });

  testWidgets('a row with onTap is pressable and calls it', (tester) async {
    var taps = 0;
    await pumpKit(
      tester,
      SizedBox(
        width: 500,
        child: KitTable(
          columns: const [
            KitColumn('Role'),
            KitColumn('Model'),
          ],
          rows: [
            KitRow(onTap: () => taps++, [
              const Text('Implementer'),
              const Text('agent-imp'),
            ]),
          ],
        ),
      ),
    );
    await tester.tap(find.text('agent-imp'));
    expect(taps, 1);
  });
}
