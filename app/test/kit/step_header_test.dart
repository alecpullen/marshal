import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  final e = tokens();

  testWidgets('the title is strong, and the current step a heading', (
    tester,
  ) async {
    await pumpKit(
      tester,
      const StepHeader(headline: 'Remove the dead fixtures'),
    );
    expect(
      styleOf(tester, 'Remove the dead fixtures').fontWeight,
      e.bodyStrong.fontWeight,
    );

    await pumpKit(
      tester,
      const StepHeader(headline: 'Remove the dead fixtures', large: true),
    );
    expect(
      styleOf(tester, 'Remove the dead fixtures').fontSize,
      e.title.fontSize,
    );
  });

  testWidgets('the result is mono and muted, and err when it failed', (
    tester,
  ) async {
    await pumpKit(
      tester,
      const StepHeader(headline: 'Mapped', result: 'Read 3 files'),
    );
    final result = styleOf(tester, 'Read 3 files');
    expect(result.fontFamily, Ember.monoFamily);
    expect(result.color, e.muted);

    await pumpKit(
      tester,
      const StepHeader(
        headline: 'Mapped',
        result: '1 failed',
        resultFailed: true,
      ),
    );
    expect(styleOf(tester, '1 failed').color, e.err);
  });

  testWidgets('a live step shows the running dot, which names its status', (
    tester,
  ) async {
    await pumpKit(
      tester,
      const StepHeader(headline: 'Waiting for your call', live: true),
    );
    expect(tester.widget<Dot>(find.byType(Dot)).status, Status.running);
  });

  testWidgets('a foldable step shows a disclosure with its own tooltip', (
    tester,
  ) async {
    await pumpKit(
      tester,
      StepHeader(headline: 'Removed them', foldable: true, onTap: () {}),
    );
    expect(hasTip(tester, find.byType(Icon), 'Fold this step'), isTrue);

    await pumpKit(
      tester,
      StepHeader(
        headline: 'Removed them',
        foldable: true,
        folded: true,
        onTap: () {},
      ),
    );
    expect(hasTip(tester, find.byType(Icon), 'Unfold this step'), isTrue);
  });

  testWidgets('tapping a step calls back', (tester) async {
    var taps = 0;
    await pumpKit(tester, StepHeader(headline: 'Mapped', onTap: () => taps++));
    await tester.tap(find.text('Mapped'));
    expect(taps, 1);
  });

  testWidgets('with no tap it is plain text, not a control', (tester) async {
    await pumpKit(tester, const StepHeader(headline: 'Mapped'));
    expect(find.byType(GestureDetector), findsNothing);
  });
}
