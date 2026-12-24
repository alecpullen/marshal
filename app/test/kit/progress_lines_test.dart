import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  final lines = [
    for (var i = 0; i < 6; i++)
      ProgressLine(time: '10:0$i', name: 'Accounts', text: 'line $i'),
  ];

  testWidgets('older lines are folded and the newest stay in order', (
    tester,
  ) async {
    var presses = 0;
    await pumpKit(
      tester,
      ProgressLines(lines: lines, onToggle: () => presses++),
    );
    expect(find.textContaining('line 1'), findsNothing);
    final tops = [
      for (final i in [2, 3, 4, 5])
        tester.getTopLeft(find.textContaining('line $i')).dy,
    ];
    expect(tops, [...tops]..sort());
    await tester.tap(find.text('Show 2 earlier updates'));
    expect(presses, 1);
  });

  testWidgets('open shows every line', (tester) async {
    await pumpKit(
      tester,
      ProgressLines(lines: lines, open: true, onToggle: () {}),
    );
    for (var i = 0; i < 6; i++) {
      expect(find.textContaining('line $i'), findsOneWidget);
    }
    expect(find.text('Hide 2 earlier updates'), findsOneWidget);
  });

  testWidgets('one line past the limit is not folded by itself', (
    tester,
  ) async {
    await pumpKit(
      tester,
      ProgressLines(lines: lines.sublist(0, 5), onToggle: () {}),
    );
    expect(find.textContaining('line 0'), findsOneWidget);
    expect(find.textContaining('earlier'), findsNothing);
  });
}
