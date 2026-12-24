import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/floor_list_model.dart'
    show planChangeWaitingLabel;
import 'package:marshal_app/src/model/revision_model.dart';
import 'package:marshal_app/src/ui/factory/plan_change_card.dart';

import '../../support/kit.dart';

/// The plan change card (plan change review plan, tasks 2 and 3): the approved
/// plan against the proposed one, the assessment's state, and the three
/// commands the person can send from it.
void main() {
  final now = DateTime.utc(2026, 12, 15, 12);

  /// One proposal as the journal holds it, read as the page reads it.
  PlanChangeView change({
    String status = 'awaiting_authorization',
    String assessmentState = 'unavailable',
    FactoryRevisionAssessment? assessment,
    String createdBy = 'studio',
    String reason = '',
    String approved = '## Task 1\nRead the item.\n## Task 2\nApprove it.\n',
    String proposed = '## Task 1\nRead the item.\n## Task 2\nShip it later.\n',
    String approvedSpec = 'Ship the work item thread.',
    String proposedSpec = 'Ship the work item thread, by the thread.',
  }) => PlanChangeView(
    id: 'rev-1',
    version: 3,
    baseRevision: 1,
    baseHash: 'hash-1',
    candidateHash: 'candidate-rev-1',
    status: status,
    assessmentState: assessmentState,
    assessment: assessment,
    createdBy: createdBy,
    createdAt: DateTime.utc(2026, 12, 15, 9),
    approved: approved,
    proposed: proposed,
    approvedSpec: approvedSpec,
    proposedSpec: proposedSpec,
    reason: reason,
  );

  FactoryRevisionAssessment assessed({
    String recommendation = 'amend',
    String strategy = 'wait_safe',
  }) => FactoryRevisionAssessment.fromJson({
    'classification': 'scope_change',
    'reason': 'the delivery is cut differently',
    'recommendation': recommendation,
    'strategy': strategy,
    'assessorId': 'planner-1',
    'candidateHash': 'candidate-rev-1',
    'baseRevision': 1,
  });

  testWidgets('shows the changed lines, the assessment and who proposed it', (
    tester,
  ) async {
    await pumpKit(
      tester,
      PlanChangeCard(
        change: change(),
        now: now,
        onAuthorize: (_, _) async {},
        onReject: () async {},
        onWithdraw: () async {},
      ),
    );

    expect(find.text(planChangeWaitingLabel), findsOneWidget);
    // The changed lines, in the kit's diff: the removed line and the added one.
    expect(find.text('Approve it.'), findsOneWidget);
    expect(find.text('Ship it later.'), findsOneWidget);
    // The three commands a person can send from the card.
    expect(find.text('Authorize'), findsOneWidget);
    expect(find.text('Reject'), findsOneWidget);
    expect(find.text('Withdraw'), findsOneWidget);
  });

  testWidgets('plan change card explains a missing assessment', (tester) async {
    for (final state in const ['not_requested', 'unavailable', 'failed']) {
      await pumpKit(
        tester,
        PlanChangeCard(
          change: change(assessmentState: state),
          now: now,
        ),
      );
      // One line says nothing assessed the change and what the person does
      // instead, in the kit's secondary text role.
      expect(find.text(noAssessmentLine), findsOneWidget, reason: state);
      expect(find.text('Not assessed'), findsNothing, reason: state);
      expect(find.text('The assessment failed'), findsNothing, reason: state);
    }
    // An assessment that answered keeps its own words, and never says there
    // was none.
    await pumpKit(
      tester,
      PlanChangeCard(
        change: change(
          assessmentState: 'assessed',
          assessment: assessed(recommendation: 'follow_up', strategy: 'hold'),
        ),
        now: now,
      ),
    );
    expect(find.text(noAssessmentLine), findsNothing);
    expect(find.textContaining('Assessed'), findsOneWidget);
  });

  testWidgets(
    'authorization sheet defaults to amend and wait_safe without an assessment',
    (tester) async {
      for (final state in const ['not_requested', 'unavailable', 'failed']) {
        String? routing;
        String? strategy;
        await pumpKit(
          tester,
          PlanChangeCard(
            change: change(assessmentState: state),
            now: now,
            onAuthorize: (r, s) async {
              routing = r;
              strategy = s;
            },
          ),
        );
        await tester.tap(find.text('Authorize'));
        await tester.pumpAndSettle();
        // The sheet opens on amend and wait_safe, so authorizing without
        // touching a choice sends the person's own default.
        await tester.tap(find.text('Authorize').last);
        await tester.pumpAndSettle();
        expect(routing, 'amend', reason: state);
        expect(strategy, 'wait_safe', reason: state);
      }
    },
  );

  testWidgets('authorizes with the defaults, each choice saying what it does', (
    tester,
  ) async {
    String? routing;
    String? strategy;
    await pumpKit(
      tester,
      PlanChangeCard(
        change: change(),
        now: now,
        onAuthorize: (r, s) async {
          routing = r;
          strategy = s;
        },
      ),
    );

    await tester.tap(find.text('Authorize'));
    await tester.pumpAndSettle();

    // Both choices are offered, and each says what it does in a sentence.
    expect(find.text('Amend'), findsOneWidget);
    expect(find.text('Follow up'), findsOneWidget);
    expect(find.text(planRoutingSentence('amend')), findsOneWidget);
    expect(find.text(planRoutingSentence('follow_up')), findsOneWidget);
    expect(find.text('Wait for a safe point'), findsOneWidget);
    expect(find.text(planStrategySentence('interrupt')), findsOneWidget);

    // Unassessed, so the defaults stand: amend, at a safe point.
    await tester.tap(find.text('Authorize').last);
    await tester.pumpAndSettle();
    expect(routing, 'amend');
    expect(strategy, 'wait_safe');
  });

  testWidgets('follows the assessment’s recommendation when there is one', (
    tester,
  ) async {
    String? routing;
    String? strategy;
    await pumpKit(
      tester,
      PlanChangeCard(
        change: change(
          assessmentState: 'assessed',
          assessment: assessed(recommendation: 'follow_up', strategy: 'hold'),
        ),
        now: now,
        onAuthorize: (r, s) async {
          routing = r;
          strategy = s;
        },
      ),
    );

    expect(find.textContaining('The assessment recommends'), findsOneWidget);
    await tester.tap(find.text('Authorize'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Authorize').last);
    await tester.pumpAndSettle();
    expect(routing, 'follow_up');
    expect(strategy, 'hold');
  });

  testWidgets('rejects and withdraws the change', (tester) async {
    var rejected = false;
    var withdrawn = false;
    await pumpKit(
      tester,
      PlanChangeCard(
        change: change(),
        now: now,
        onReject: () async => rejected = true,
        onWithdraw: () async => withdrawn = true,
      ),
    );

    await tester.tap(find.text('Reject'));
    await tester.pumpAndSettle();
    expect(rejected, isTrue);

    await tester.tap(find.text('Withdraw'));
    await tester.pumpAndSettle();
    expect(withdrawn, isTrue);
  });

  testWidgets('the card says why, first', (tester) async {
    const reason = 'The first plan missed the cache.';
    await pumpKit(
      tester,
      PlanChangeCard(
        change: change(reason: reason),
        now: now,
        onAuthorize: (_, _) async {},
      ),
    );
    expect(find.text(reason), findsOneWidget);
    // The reason reads before the change it explains.
    expect(
      tester.getTopLeft(find.text(reason)).dy,
      lessThan(tester.getTopLeft(find.text('Ship it later.')).dy),
    );
  });

  testWidgets('the difference shows what changed', (tester) async {
    await pumpKit(
      tester,
      PlanChangeCard(
        change: change(
          approvedSpec: 'Ship the work item thread.',
          proposedSpec: 'Ship the work item thread, by the thread.',
        ),
        now: now,
      ),
    );
    await tester.tap(find.text('Show the difference'));
    await tester.pumpAndSettle();

    // The plan first, then the specification, each with its changed lines.
    expect(find.text('The change'), findsOneWidget);
    expect(find.text('Plan'), findsOneWidget);
    expect(find.text('Spec'), findsOneWidget);
    expect(find.text('Approve it.'), findsWidgets);
    expect(find.text('Ship it later.'), findsWidgets);
    expect(
      find.text('Ship the work item thread, by the thread.'),
      findsWidgets,
    );
    expect(
      tester.getTopLeft(find.text('Plan')).dy,
      lessThan(tester.getTopLeft(find.text('Spec')).dy),
    );
  });

  testWidgets('the difference leaves out a specification that did not change', (
    tester,
  ) async {
    await pumpKit(
      tester,
      PlanChangeCard(
        change: change(approvedSpec: 'Same spec.', proposedSpec: 'Same spec.'),
        now: now,
      ),
    );
    await tester.tap(find.text('Show the difference'));
    await tester.pumpAndSettle();
    expect(find.text('Plan'), findsOneWidget);
    expect(find.text('Spec'), findsNothing);
  });

  testWidgets('a change from elsewhere names its thread and links to it', (
    tester,
  ) async {
    var opened = false;
    await pumpKit(
      tester,
      PlanChangeCard(
        change: change(createdBy: 'thread:t-1'),
        now: now,
        threadTitle: 'Switching accounts',
        onOpenThread: () => opened = true,
      ),
    );
    expect(find.text('Proposed by Switching accounts'), findsOneWidget);
    await tester.tap(find.text('Proposed by Switching accounts'));
    await tester.pumpAndSettle();
    expect(opened, isTrue);

    // Inside the thread it proposed it, the name is plain text: the person is
    // already there.
    await pumpKit(
      tester,
      PlanChangeCard(
        change: change(createdBy: 'thread:t-1'),
        now: now,
        threadTitle: 'Switching accounts',
        insideThread: true,
        onOpenThread: () => opened = false,
      ),
    );
    expect(find.text('Proposed by Switching accounts'), findsOneWidget);
    await tester.tap(
      find.text('Proposed by Switching accounts'),
      warnIfMissed: false,
    );
    await tester.pumpAndSettle();
    expect(opened, isTrue);
  });

  testWidgets('a stale proposal says so and offers to propose it again', (
    tester,
  ) async {
    var reproposed = false;
    await pumpKit(
      tester,
      PlanChangeCard(
        change: change(),
        now: now,
        onAuthorize: (_, _) async => throw BridgeFailure(
          409,
          'proposal rev-1 was written against revision 1, which is no longer '
          'active: authorize a fresh proposal',
        ),
        onRepropose: () async => reproposed = true,
      ),
    );

    await tester.tap(find.text('Authorize'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Authorize').last);
    await tester.pumpAndSettle();

    // The bridge's own words, and the one thing that clears them.
    expect(find.textContaining('is no longer active'), findsOneWidget);
    final again = find.textContaining('Propose this change against revision 2');
    expect(again, findsOneWidget);
    await tester.tap(again);
    await tester.pumpAndSettle();
    expect(reproposed, isTrue);
  });

  testWidgets(
    'an authorized change applies at the next step, and offers Retry',
    (tester) async {
      var retried = false;
      await pumpKit(
        tester,
        PlanChangeCard(
          change: change(status: 'authorized'),
          now: now,
          itemStopped: true,
          onRetry: () async => retried = true,
        ),
      );

      expect(
        find.textContaining('applies at the item’s next step'),
        findsOneWidget,
      );
      // It is not an ask any more: no Authorize on a change already authorized.
      expect(find.text('Authorize'), findsNothing);
      await tester.tap(find.text('Retry'));
      await tester.pumpAndSettle();
      expect(retried, isTrue);
    },
  );
}
