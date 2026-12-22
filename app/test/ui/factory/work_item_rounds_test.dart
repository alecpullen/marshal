import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/work_item_model.dart'
    show
        WorkItemView,
        noRoundCauseWords,
        roundCauseWords,
        roundNumberWords,
        roundsLabel;
import 'package:marshal_app/src/ui/factory/work_item_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/kit.dart';

/// The item panel's round list (design D7): each round names its causes in
/// words, and the line above them sums what the rounds were spent on.
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  testWidgets('the item panel names each round and what it was for', (
    tester,
  ) async {
    final item = factoryItem(
      state: 'needs_input',
      decision: FactoryDecision(
        id: 'd-1',
        kind: 'not_converging',
        question: '',
        reason: 'the rounds are not converging',
        effectID: '',
        createdAt: '2026-11-17T09:30:00Z',
      ),
      rounds: [
        factoryRound(number: 1, causes: ['first']),
        factoryRound(number: 2, causes: ['ci']),
        factoryRound(number: 3, causes: ['conflict']),
        factoryRound(number: 4, causes: ['question']),
        factoryRound(number: 5, causes: ['resume']),
      ],
    );
    await pumpKit(
      tester,
      WorkItemScreen(
        item: WorkItemView.of('local', item),
        now: now,
        pulls: const [],
      ),
      width: 1000,
      height: 2400,
    );

    expect(
      find.byWidgetPredicate(
        (widget) => widget is Label && widget.text == roundsLabel,
      ),
      findsOneWidget,
    );
    // The line sums the rounds above the round list (D11, D13).
    expect(
      find.text('Repair 2 of 3 · 1 merge · 1 question · 1 resume'),
      findsOneWidget,
    );
    for (final round in item.rounds) {
      expect(find.text(roundNumberWords(round.number)), findsOneWidget);
    }
    for (final cause in ['first', 'ci', 'conflict', 'question', 'resume']) {
      expect(find.text(roundCauseWords(cause)), findsOneWidget, reason: cause);
    }
  });

  testWidgets('rounds without causes are left out (D13)', (tester) async {
    final item = factoryItem(
      state: 'implementing',
      rounds: [factoryRound(number: 1), factoryRound(number: 2)],
    );
    await pumpKit(
      tester,
      WorkItemScreen(
        item: WorkItemView.of('local', item),
        now: now,
        pulls: const [],
      ),
      width: 1000,
      height: 2400,
    );

    // Rounds get their own section only when a round has a recorded cause.
    expect(
      find.byWidgetPredicate(
        (widget) => widget is Label && widget.text == roundsLabel,
      ),
      findsNothing,
    );
    expect(find.text('Round 2'), findsNothing);
    expect(find.text(noRoundCauseWords), findsNothing);
  });
}
