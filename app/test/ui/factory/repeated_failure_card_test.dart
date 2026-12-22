import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart' hide CheckState;
import 'package:marshal_app/src/model/model_choices.dart';
import 'package:marshal_app/src/model/work_item_model.dart';
import 'package:marshal_app/src/ui/factory/work_item_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/kit.dart';

/// The card a step that keeps failing raises (journal-size design J3): the
/// Studio names the situation in its own words and puts the bridge's reason —
/// the step, how many times it failed and the error — in the body, with the two
/// answers the decision takes.
void main() {
  final now = DateTime.utc(2026, 12, 12, 12);

  const reason =
      'restack failed 3 times in a row with the same error: rebasing onto '
      '1f2e3d4 conflicts in app/lib/src/ui/factory/item_asks.dart';

  /// An item stopped on a step that failed the same way three times.
  FactoryItem repeatedFailureItem() => factoryItem(
    state: 'needs_input',
    approvals: [factoryApproval()],
    decision: FactoryDecision.fromJson({
      'id': 'decision-1',
      'kind': 'repeated_failure',
      'question':
          'This step has failed the same way three times. Retry it, or stop '
          'the item?',
      'reason': reason,
      'effectId': '',
      'createdAt': '2026-12-12T11:00:00Z',
    }),
    history: [factoryEvent(1, 'repeated_failure', reason)],
  );

  Future<void> pump(WidgetTester tester) => pumpKit(
    tester,
    WorkItemScreen(
      item: WorkItemView.of('local', repeatedFailureItem()),
      now: now,
      models: [
        ModelChoice(ref: 'local/deep', provider: 'local', model: 'deep'),
      ],
      onRetryWork: (_) async {},
      onStop: () async {},
    ),
    width: 1000,
    height: 1600,
  );

  testWidgets('the stop card shows the title and the bridge reason', (
    tester,
  ) async {
    await pump(tester);

    // One box says why and carries the decision (D12).
    expect(find.byType(WhyBlock), findsOneWidget);
    expect(find.byType(AskCard), findsNothing);
    final card = find.byType(WhyBlock);
    expect(
      find.descendant(of: card, matching: find.text('Failing repeatedly')),
      findsOneWidget,
    );
    // The body is the bridge's own sentence, not a re-wording of it: it names
    // the step, the count and the error.
    expect(
      find.descendant(of: card, matching: find.text(reason)),
      findsOneWidget,
    );
  });

  testWidgets('the card offers the retry the decision takes', (tester) async {
    await pump(tester);

    // The first decision action is in the page's header (D11).
    expect(find.widgetWithText(Btn, retryLabel), findsOneWidget);
  });
}
