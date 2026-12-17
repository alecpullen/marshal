import 'dart:convert';

import 'package:flutter/widgets.dart' show EditableText;
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart' show BridgeFailure;
import 'package:marshal_app/src/model/work_item_model.dart'
    show WorkItemView, mergeCapHeadline, retryLabel;
import 'package:marshal_app/src/ui/factory/item_asks.dart';
import 'package:marshal_app/src/ui/factory/recovery_form.dart';

import '../../model/support.dart';
import '../../support/kit.dart';

FactoryItemStatus _status({
  bool retryNeedsRounds = false,
  bool retryNeedsMerges = false,
  String next = 'implement',
  int nextRound = 2,
}) => FactoryItemStatus(
  itemID: 'item-1',
  next: next,
  nextRound: nextRound,
  retryNeedsRounds: retryNeedsRounds,
  retryNeedsMerges: retryNeedsMerges,
  unpushed: 0,
  unpushedKnown: false,
  observedAt: '2026-11-17T09:45:00Z',
  waitingSince: '2026-11-17T09:45:00Z',
);

FactoryItem _mergeCapItem() => factoryItem(
  state: 'needs_input',
  decision: FactoryDecision(
    id: 'd-merge',
    kind: 'merge_cap',
    question: '',
    reason:
        'pull request #305 conflicts with main and this approval has used '
        '3 of its 6 conflict merges; grant merges to have the conflict '
        'repaired, or resolve it by hand',
    effectID: '',
    createdAt: '2026-11-17T09:30:00Z',
  ),
  rounds: [
    factoryRound(number: 1, causes: ['first']),
    factoryRound(number: 2, causes: ['conflict']),
    factoryRound(number: 3, causes: ['conflict']),
    factoryRound(number: 4, causes: ['conflict']),
  ],
);

FactoryItem _exhaustedItem() => factoryItem(
  state: 'needs_input',
  decision: FactoryDecision(
    id: 'd-exhausted',
    kind: 'exhausted',
    question: '',
    reason: 'implementation round allowance exhausted',
    effectID: '',
    createdAt: '2026-11-17T09:30:00Z',
  ),
  rounds: [
    factoryRound(number: 1, causes: ['first']),
    factoryRound(number: 2, causes: ['review']),
    factoryRound(number: 3, causes: ['review']),
  ],
);

/// The stop cards for rounds (design D3, D7): the exhausted card adds
/// repair rounds, the merge-cap card says how many merges main has cost and
/// adds merges, and a refusal is the bridge's own words under the card.
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  testWidgets('the exhausted card adds repair rounds', (tester) async {
    RecoveryChoice? chosen;
    await pumpKit(
      tester,
      ItemAsks(
        item: WorkItemView.of(
          'local',
          _exhaustedItem(),
          status: _status(retryNeedsRounds: true),
        ),
        now: now,
        onRetryWork: (choice) async => chosen = choice,
      ),
      width: 900,
      height: 1800,
    );

    expect(find.text('Extra rounds'), findsOneWidget);
    expect(find.text('Extra merges'), findsNothing);

    await tester.tap(find.text(retryLabel));
    await tester.pump();

    expect(chosen, isNotNull);
    expect(chosen!.rounds, 1);
    expect(chosen!.merges, 0);
  });

  testWidgets('the merge-cap card says how many merges and adds merges', (
    tester,
  ) async {
    RecoveryChoice? chosen;
    await pumpKit(
      tester,
      ItemAsks(
        item: WorkItemView.of(
          'local',
          _mergeCapItem(),
          status: _status(retryNeedsMerges: true),
        ),
        now: now,
        onRetryWork: (choice) async => chosen = choice,
      ),
      width: 900,
      height: 1800,
    );

    expect(find.text(mergeCapHeadline), findsOneWidget);
    expect(
      find.textContaining(
        'Main has cost 3 of the 6 conflict merges this approval allows.',
      ),
      findsOneWidget,
    );
    expect(find.text('Extra merges'), findsOneWidget);
    expect(find.text('Extra rounds'), findsNothing);

    await tester.enterText(find.byType(EditableText).first, '2');
    await tester.pump();
    await tester.tap(find.text(retryLabel));
    await tester.pump();

    expect(chosen, isNotNull);
    expect(chosen!.merges, 2);
    expect(chosen!.rounds, 0);
  });

  testWidgets('a retry the bridge refuses says so under the card', (
    tester,
  ) async {
    await pumpKit(
      tester,
      ItemAsks(
        item: WorkItemView.of(
          'local',
          _mergeCapItem(),
          status: _status(retryNeedsMerges: true),
        ),
        now: now,
        onRetryWork: (_) async => throw BridgeFailure(
          409,
          jsonEncode({
            'error':
                'factory conflict: the retry answers a decision this item '
                'is no longer stopped on',
            'code': 'conflict',
          }),
        ),
      ),
      width: 900,
      height: 1800,
    );

    // The retry pressed before a field changes still sends the merge limit
    // that ran out, so the bridge refuses it and the card says so.
    await tester.tap(find.text(retryLabel));
    await tester.pump();
    await tester.pump();

    expect(
      find.text(
        'factory conflict: the retry answers a decision this item is no '
        'longer stopped on',
      ),
      findsOneWidget,
    );
    expect(find.text('Try again'), findsOneWidget);
  });
}
