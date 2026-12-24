import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  testWidgets('a line that opens something ends in a chevron and opens it', (
    tester,
  ) async {
    var opened = 0;
    await pumpKit(
      tester,
      SizedBox(
        width: 500,
        child: WorkerLine(
          name: 'Reviewer, round 1',
          line: 'Finished',
          status: Status.idle,
          time: '7m',
          onTap: () => opened++,
        ),
      ),
    );
    expect(find.byIcon(Glyphs.chevron_right), findsOneWidget);
    await tester.tap(find.text('Reviewer, round 1'));
    expect(opened, 1);
  });

  testWidgets('a line with nothing to open draws no chevron', (tester) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 500,
        child: WorkerLine(
          name: 'Implementer',
          line: 'Working',
          status: Status.running,
        ),
      ),
    );
    expect(find.byIcon(Glyphs.chevron_right), findsNothing);
  });
}
