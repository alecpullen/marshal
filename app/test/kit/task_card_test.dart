import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  testWidgets('a job names itself, links out and offers the whole prompt', (
    tester,
  ) async {
    var toggles = 0;
    var plans = 0;
    await pumpKit(
      tester,
      TaskCard(
        title: 'Review R6, round 1',
        summary: 'Check the change.',
        body: 'the whole prompt',
        open: false,
        onToggle: () => toggles++,
        links: [LabelLink('Plan', onTap: () => plans++)],
      ),
    );
    expect(find.text('the whole prompt'), findsNothing);
    await tester.tap(find.text('Plan'));
    await tester.tap(find.text('Show it all'));
    expect((plans, toggles), (1, 1));
  });

  testWidgets('without a job it shows three lines of the first paragraph', (
    tester,
  ) async {
    await pumpKit(
      tester,
      TaskCard(
        excerpt: 'The first paragraph.',
        body: 'The first paragraph.\n\nAnd the rest.',
        open: false,
        onToggle: () {},
      ),
    );
    expect(tester.widget<Text>(find.text('The first paragraph.')).maxLines, 3);

    await pumpKit(
      tester,
      TaskCard(
        excerpt: 'The first paragraph.',
        body: 'The first paragraph.\n\nAnd the rest.',
        open: true,
        onToggle: () {},
      ),
    );
    expect(find.textContaining('And the rest.'), findsOneWidget);
    expect(find.text('Show less'), findsOneWidget);
  });
}
