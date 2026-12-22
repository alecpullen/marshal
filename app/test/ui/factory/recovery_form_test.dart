import 'package:flutter/widgets.dart' show EditableText;
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/model_choices.dart';
import 'package:marshal_app/src/model/work_item_model.dart';
import 'package:marshal_app/src/ui/factory/item_asks.dart';
import 'package:marshal_app/src/ui/factory/recovery_form.dart';

import '../../model/support.dart';
import '../../support/kit.dart';

/// The retry form pre-fills its note from the bridge's brief (retry
/// guidance): a not-converging stop opens with the findings the reviews kept
/// finding, editable, in place of `Continue`, and opens with `Continue` when the
/// bridge serves no brief.
void main() {
  final now = DateTime.utc(2026, 12, 12, 12);

  const brief =
      'The reviews keep finding the following. Fix each one, and say in '
      'your report how each is fixed:\n'
      '- [should-fix] A finding the rounds kept finding: the body.';

  FactoryItem stoppedItem() => factoryItem(
    state: 'needs_input',
    approvals: [factoryApproval()],
    decision: FactoryDecision(
      id: 'decision-1',
      kind: 'not_converging',
      question: '',
      reason: 'should-fix and blocking per review: 1, 1, 1',
      effectID: '',
      createdAt: '2026-12-12T11:00:00Z',
    ),
    rounds: [
      factoryRound(
        review: factoryReview(
          findings: [
            factoryFinding(severity: 'should-fix', title: 'A finding'),
          ],
        ),
        ci: factoryCI(checks: [factoryCheck()]),
      ),
    ],
  );

  FactoryItemStatus status({String retryBrief = ''}) => FactoryItemStatus(
    itemID: 'item-1',
    next: 'implement',
    nextRound: 2,
    retryNeedsRounds: true,
    retryNeedsMerges: false,
    retryBrief: retryBrief,
    unpushed: 0,
    unpushedKnown: false,
    observedAt: '2026-12-12T11:45:00Z',
    waitingSince: '2026-12-12T11:45:00Z',
  );

  /// The form's note field: its last editable text, the rounds field first.
  Finder noteField() => find.byType(EditableText).last;

  Future<void> pump(WidgetTester tester, {String retryBrief = ''}) => pumpKit(
    tester,
    ItemAsks(
      item: WorkItemView.of(
        'local',
        stoppedItem(),
        status: status(retryBrief: retryBrief),
      ),
      now: now,
      models: [
        ModelChoice(ref: 'local/deep', provider: 'local', model: 'deep'),
      ],
      onRetryWork: (_) async {},
    ),
    width: 1000,
    height: 1800,
  );

  testWidgets('recovery form opens with the brief', (tester) async {
    await pump(tester, retryBrief: brief);

    expect(find.byType(RecoveryForm), findsOneWidget);
    expect(tester.widget<EditableText>(noteField()).controller.text, brief);
  });

  testWidgets('recovery form defaults to Continue without a brief', (
    tester,
  ) async {
    await pump(tester);

    expect(find.byType(RecoveryForm), findsOneWidget);
    expect(
      tester.widget<EditableText>(noteField()).controller.text,
      'Continue',
    );
  });
}
