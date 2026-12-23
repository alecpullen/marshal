import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../support/kit.dart';

void main() {
  TriageCard triageCard({
    String title = 'Should the capture branch keep the old shim?',
    List<AskAction>? actions,
    List<AskAction> footer = const [],
    double? minHeight,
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
    footer: footer,
    minHeight: minHeight,
    status: Status.needsYou,
  );

  Widget deck({
    TriageCard? card,
    String title = 'First card',
    Widget? next,
    VoidCallback? onNext,
    VoidCallback? onPrevious,
  }) => SizedBox(
    width: 390,
    child: TriageDeck(
      position: 1,
      total: 4,
      card: card ?? triageCard(title: title),
      next: next,
      onNext: onNext,
      onPrevious: onPrevious,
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

  testWidgets('the primary is 52 high and a choice 50', (tester) async {
    await pumpKit(
      tester,
      deck(
        card: triageCard(
          actions: [
            AskAction('Drop it', primary: true, onTap: () {}),
            AskAction('Keep the shim', onTap: () {}),
          ],
        ),
      ),
    );
    final primary = tester.getRect(
      find.ancestor(of: find.text('Drop it'), matching: find.byType(Btn)),
    );
    final choice = tester.getRect(
      find.ancestor(of: find.text('Keep the shim'), matching: find.byType(Btn)),
    );
    expect(primary.height, Sizes.primaryTouch);
    expect(choice.height, Sizes.choiceTouch);
  });

  testWidgets('the footer shares one row under the choices', (tester) async {
    await pumpKit(
      tester,
      deck(
        card: triageCard(
          actions: [
            AskAction('Drop it', primary: true, onTap: () {}),
            AskAction('Keep the shim', onTap: () {}),
          ],
          footer: [
            AskAction('Answer in words', onTap: () {}),
            AskAction('Skip for now', onTap: () {}),
          ],
        ),
      ),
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
    final skip = tester.getRect(
      find.ancestor(of: find.text('Skip for now'), matching: find.byType(Btn)),
    );
    expect(answer.top, moreOrLessEquals(skip.top, epsilon: 0.5));
    expect(answer.top, greaterThan(keep.bottom));
    expect(answer.height, Sizes.touch);
    expect(keep.height, Sizes.choiceTouch);
  });

  testWidgets('a short card with a minimum height keeps its actions at the '
      'bottom', (tester) async {
    await pumpKit(
      tester,
      deck(
        card: triageCard(
          actions: [AskAction('Drop it', primary: true, onTap: () {})],
          minHeight: 500,
        ),
      ),
    );
    final card = tester.getRect(find.byType(TriageCard));
    final action = tester.getRect(
      find.ancestor(of: find.text('Drop it'), matching: find.byType(Btn)),
    );
    expect(card.height, 500);
    expect(
      action.bottom,
      moreOrLessEquals(card.bottom - Space.s20, epsilon: 1),
    );
  });

  testWidgets('a tall card grows past its minimum', (tester) async {
    await pumpKit(
      tester,
      deck(
        card: TriageCard(
          eyebrow: 'Question · implementer',
          age: '6h',
          context: 'Restack the capture branch · marshal',
          title: 'A long question',
          body: List.filled(
            4,
            'A long paragraph of text that wraps.',
          ).join(' '),
          actions: [AskAction('Drop it', primary: true, onTap: () {})],
          minHeight: 100,
          status: Status.needsYou,
        ),
      ),
    );
    final card = tester.getRect(find.byType(TriageCard));
    expect(card.height, greaterThan(100));
  });

  testWidgets('a swipe left is next and right is previous', (tester) async {
    var next = 0;
    var previous = 0;
    await pumpKit(
      tester,
      deck(onNext: () => next++, onPrevious: () => previous++),
    );
    await tester.fling(find.byType(TriageCard), const Offset(-250, 0), 800);
    await tester.pumpAndSettle();
    expect(next, 1);
    expect(previous, 0);
    await tester.fling(find.byType(TriageCard), const Offset(250, 0), 800);
    await tester.pumpAndSettle();
    expect(next, 1);
    expect(previous, 1);
  });

  testWidgets('a slow drag does nothing', (tester) async {
    var moved = 0;
    await pumpKit(
      tester,
      deck(onNext: () => moved++, onPrevious: () => moved++),
    );
    await tester.timedDrag(
      find.byType(TriageCard),
      const Offset(-120, 0),
      const Duration(seconds: 2),
    );
    await tester.pumpAndSettle();
    expect(moved, 0);
  });
}
