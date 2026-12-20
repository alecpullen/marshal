import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  TriageCard triageCard({
    String title = 'Should the capture branch keep the old shim?',
    List<AskAction>? actions,
  }) => TriageCard(
    eyebrow: 'Question · implementer',
    age: '6h',
    context: 'Restack the capture branch · marshal',
    title: title,
    body: 'Keeping it means two code paths until 0.9.',
    actions:
        actions ??
        [
          AskAction('Drop it', primary: true, onTap: () {}),
          AskAction('Keep the shim', onTap: () {}),
        ],
    status: Status.needsYou,
  );

  Widget deck({TriageCard? card, String title = 'First card', Widget? next}) =>
      SizedBox(
        width: 390,
        child: TriageDeck(
          position: 1,
          total: 4,
          card: card ?? triageCard(title: title),
          next: next,
        ),
      );

  testWidgets('shows position and total', (tester) async {
    await pumpKit(tester, deck());
    expect(find.text('Needs you · 1 of 4'), findsOneWidget);
  });

  testWidgets('the primary action is first and full width', (tester) async {
    await pumpKit(
      tester,
      deck(
        card: triageCard(
          actions: [
            AskAction('Drop it', primary: true, onTap: () {}),
            AskAction('Keep the shim', onTap: () {}),
            AskAction('Answer in words', onTap: () {}),
            AskAction('Skip for now', onTap: () {}),
          ],
        ),
      ),
    );
    final buttons = tester.widgetList<Btn>(find.byType(Btn)).toList();
    expect(buttons.first.primary, isTrue);
    expect(buttons.map((b) => b.expand), everyElement(isTrue));
    final primary = tester.getRect(
      find.ancestor(of: find.text('Drop it'), matching: find.byType(Btn)),
    );
    final keep = tester.getRect(
      find.ancestor(of: find.text('Keep the shim'), matching: find.byType(Btn)),
    );
    final answer = tester.getRect(
      find.ancestor(
        of: find.text('Answer in words'),
        matching: find.byType(Btn),
      ),
    );
    expect(primary.bottom, lessThanOrEqualTo(keep.top));
    expect(keep.top, moreOrLessEquals(answer.top, epsilon: 0.5));
    expect(primary.width, greaterThan(keep.width));
    expect(primary.height, greaterThanOrEqualTo(Sizes.touch));
  });

  testWidgets('the lip appears only with next', (tester) async {
    await pumpKit(tester, deck(next: const Text('Next card')));
    expect(find.text('Next card'), findsOneWidget);

    await pumpKit(tester, deck());
    expect(find.text('Next card'), findsNothing);
  });

  testWidgets('advancing animates, and is immediate under reduce motion', (
    tester,
  ) async {
    await pumpKit(tester, deck(title: 'First card'));
    FadeTransition fade() => tester.widget<FadeTransition>(
      find.descendant(
        of: find.byType(TriageDeck),
        matching: find.byType(FadeTransition),
      ),
    );
    expect(fade().opacity.value, 1);

    await pumpKit(tester, deck(title: 'Second card'));
    expect(fade().opacity.value, lessThan(1));
    await tester.pump(const Duration(milliseconds: 60));
    expect(fade().opacity.value, inExclusiveRange(0, 1));
    await tester.pumpAndSettle();
    expect(fade().opacity.value, 1);

    await pumpKit(tester, deck(title: 'Third card'), reduceMotion: true);
    await pumpKit(tester, deck(title: 'Fourth card'), reduceMotion: true);
    expect(fade().opacity.value, 1);
  });
}
