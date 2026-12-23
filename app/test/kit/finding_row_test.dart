import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  final e = tokens();

  testWidgets('names the finding, its sentence and its file', (tester) async {
    await pumpKit(
      tester,
      const FindingRow(
        title: 'The deck builds its own list',
        severity: 'nit',
        detail: 'The plan asked for the other one.',
        file: 'now_asks.dart:42',
      ),
    );
    expect(find.text('The plan asked for the other one.'), findsOneWidget);
    expect(styleOf(tester, 'now_asks.dart:42').fontFamily, Ember.monoFamily);
    expect(find.text('Blocking'), findsNothing);
  });

  testWidgets('a finding a repair must answer says so', (tester) async {
    await pumpKit(
      tester,
      const FindingRow(title: 'It loses work', severity: 'blocking'),
    );
    expect(styleOf(tester, 'Blocking').color, e.err);
    await pumpKit(
      tester,
      const FindingRow(title: 'It is slow', severity: 'should-fix'),
    );
    expect(styleOf(tester, 'Should fix').color, e.warn);
  });
}
