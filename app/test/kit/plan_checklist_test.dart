import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  final e = tokens();

  testWidgets('the label counts the done steps', (tester) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 600,
        child: PlanChecklist(
          steps: [
            PlanStep(
              'Map the routes',
              state: PlanStepState.done,
              duration: '8m',
            ),
            PlanStep('Move validation', state: PlanStepState.done),
            PlanStep('Restack onto main', state: PlanStepState.stopped),
            PlanStep('Write down what changed'),
          ],
        ),
      ),
    );
    expect(find.text('Plan'), findsOneWidget);
    expect(find.text('2 of 4 done'), findsOneWidget);
    expect(styleOf(tester, '2 of 4 done').color, e.muted);
    expect(styleOf(tester, '2 of 4 done').fontSize, e.small.fontSize);
  });

  testWidgets('a stopped step is err, a pending one faint and muted', (
    tester,
  ) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 600,
        child: PlanChecklist(
          steps: [
            PlanStep('Done step', state: PlanStepState.done),
            PlanStep('Stopped step', state: PlanStepState.stopped),
            PlanStep('Pending step'),
          ],
        ),
      ),
    );
    expect(tester.widget<Icon>(find.byIcon(Glyphs.checkmark)).color, e.ok);
    expect(tester.widget<Icon>(find.byIcon(Glyphs.xmark)).color, e.err);
    expect(tester.widget<Icon>(find.byIcon(Glyphs.circle)).color, e.faint);
    expect(styleOf(tester, 'Done step').color, e.fg);
    expect(styleOf(tester, 'Stopped step').color, e.fg);
    expect(styleOf(tester, 'Pending step').color, e.muted);
  });

  testWidgets('a step shows its duration in mono at the right', (tester) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 600,
        child: PlanChecklist(
          steps: [
            PlanStep(
              'Map the routes',
              state: PlanStepState.done,
              duration: '8m',
            ),
            PlanStep('Write down what changed'),
          ],
        ),
      ),
    );
    expect(styleOf(tester, '8m').fontFamily, Ember.monoFamily);
    expect(
      tester.getTopLeft(find.text('8m')).dx,
      greaterThan(tester.getTopLeft(find.text('Map the routes')).dx),
    );
    expect(find.textContaining('m'), findsOneWidget);
  });

  testWidgets('hairlines separate the rows', (tester) async {
    await pumpKit(
      tester,
      const SizedBox(
        width: 600,
        child: PlanChecklist(
          steps: [
            PlanStep('One', state: PlanStepState.done),
            PlanStep('Two'),
          ],
        ),
      ),
    );
    expect(find.byType(Hairline), findsOneWidget);
  });
}
