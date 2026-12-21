import 'package:flutter/widgets.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  final e = tokens();

  testWidgets('failed takes the failing border', (tester) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 640,
        child: WhyBlock(
          status: Status.failed,
          heading: 'Why it stopped',
          sentence:
              'The restack was refused: **main moved 3 commits** since the '
              'plan was approved.',
        ),
      ),
    );
    final d = decorationUnder(tester, find.byType(WhyBlock));
    expect(d.color, e.card);
    expect(borderColour(d), e.failing);
    expect(d.borderRadius, BorderRadius.circular(Radii.panel));
    expect(styleOf(tester, 'Why it stopped').color, e.err);

    await pumpKit(
      tester,
      const SizedBox(
        width: 640,
        child: WhyBlock(
          status: Status.needsYou,
          heading: 'Why it needs you',
          sentence: 'A worker is waiting on **your answer**.',
        ),
      ),
    );
    expect(
      borderColour(decorationUnder(tester, find.byType(WhyBlock))),
      e.attention,
    );
  });

  testWidgets('shows the excerpt in mono', (tester) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 640,
        child: WhyBlock(
          status: Status.failed,
          heading: 'Why it stopped',
          sentence: 'The restack was refused.',
          excerpt:
              'restack refused: base a1f3e09 → 7c2d4b1\n'
              'conflict  web/bridge/factory_routing.go  (+41 −12 on main)',
        ),
      ),
    );
    expect(
      styleOf(
        tester,
        'restack refused: base a1f3e09 → 7c2d4b1\n'
        'conflict  web/bridge/factory_routing.go  (+41 −12 on main)',
      ).fontFamily,
      Ember.monoFamily,
    );
  });

  testWidgets('actions call back', (tester) async {
    var retried = 0;
    await pumpKit(
      tester,
      SizedBox(
        width: 640,
        child: WhyBlock(
          status: Status.failed,
          heading: 'Why it stopped',
          sentence: 'The restack was refused.',
          actions: [
            AskAction('Retry as is', onTap: () {}),
            AskAction(
              'Retry on new base',
              primary: true,
              onTap: () => retried++,
            ),
          ],
        ),
      ),
    );
    await tester.tap(find.text('Retry on new base'));
    expect(retried, 1);
  });
}
