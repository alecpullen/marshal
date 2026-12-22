import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/floor_list_model.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/overview_model.dart' show HostCapacity;
import 'package:marshal_app/src/model/revision_model.dart';

import 'support.dart';

/// The plan change waiting for the person (plan change review plan, tasks 2
/// and 3): the Floor says the item is theirs and offers to open it, the item
/// shows the approved plan against the proposed one, and the assessment says
/// whether anything judged the change.
void main() {
  final now = DateTime.utc(2026, 12, 15, 12);

  /// One proposal as the journal holds it.
  FactoryRevisionProposal proposal({
    String id = 'rev-1',
    int version = 3,
    String status = 'awaiting_authorization',
    String assessmentState = 'unavailable',
    FactoryRevisionAssessment? assessment,
    String plan = '## Task 1\nRead it.\n## Task 2\nShip it later.\n',
  }) => FactoryRevisionProposal.fromJson({
    'id': id,
    'version': version,
    'baseRevision': 1,
    'baseHash': 'hash-1',
    'plan': plan,
    'spec': 'Ship the work item thread.',
    'candidateHash': 'candidate-$id',
    'createdBy': 'studio',
    'autoAssess': true,
    'status': status,
    'assessmentState': assessmentState,
    'assessment': ?assessment?.toJson(),
    'createdAt': '2026-12-15T09:00:00Z',
    'updatedAt': '2026-12-15T09:00:00Z',
  });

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

  /// The Floor's orders over [items], as the shell builds them.
  List<FloorOrderSummary> ordersOf(
    List<({String host, FactoryItem item})> items,
  ) => buildFloorModel(
    items: items,
    independentAgents: const [],
    hosts: const <HostCapacity>[],
    needsYouCount: 0,
    readyPullCount: 0,
  ).allOrders;

  FactoryItemStatus personStatus(String id, {String since = ''}) =>
      FactoryItemStatus(
        itemID: id,
        cause: '',
        next: '',
        nextRound: 0,
        retryNeedsRounds: false,
        unpushed: 0,
        unpushedKnown: false,
        observedAt: now.toIso8601String(),
        waitingOn: 'person',
        waitingSince: since,
      );

  group('the plan change the item carries', () {
    test('is the proposal still in play, whatever the item is doing', () {
      final item = factoryItem(state: 'implementing', proposals: [proposal()]);
      final change = PlanChangeView.of(item);
      expect(change, isNotNull);
      expect(change!.id, 'rev-1');
      expect(change.version, 3);
      expect(change.baseRevision, 1);
      expect(change.candidateHash, 'candidate-rev-1');
      expect(change.awaitingPerson, isTrue);
      expect(change.authorizedNotApplied, isFalse);
    });

    test('is not one the person already answered', () {
      for (final status in [
        'activated',
        'rejected',
        'superseded',
        'follow_up_pending',
        'followed_up',
      ]) {
        expect(
          PlanChangeView.of(factoryItem(proposals: [proposal(status: status)])),
          isNull,
          reason: 'a $status proposal is history, not the person’s move',
        );
      }
    });

    test('is an authorized one that applies at the next step', () {
      final change = PlanChangeView.of(
        factoryItem(proposals: [proposal(status: 'authorized')]),
      );
      expect(change, isNotNull);
      expect(change!.awaitingPerson, isFalse);
      expect(change.authorizedNotApplied, isTrue);
      expect(change.stateWords, contains('next step'));
    });

    test('compares the approved plan against the proposed one', () {
      final change = PlanChangeView.of(factoryItem(proposals: [proposal()]))!;
      expect(change.approved, contains('Approve it.'));
      // The changed lines are the lines that differ, each on its own row, so
      // what the person reads is the plan's own text (plan change review plan,
      // task 2).
      final diff = change.diff;
      expect(diff, contains('-Approve it.'));
      expect(diff, contains('+Ship it later.'));
      // Only the lines that differ are drawn: the plan's own text, and nothing
      // the person already read (plan change review plan, task 2).
      expect(diff, isNot(contains('+## Task 1')));
    });

    test('says nothing was assessed when the assessment never ran', () {
      final change = PlanChangeView.of(factoryItem(proposals: [proposal()]))!;
      expect(change.assessmentState, 'unavailable');
      expect(change.assessmentWords, 'Not assessed');
      // Nothing to defer to: the person chooses, and the default routing and
      // strategy stand.
      expect(change.recommendedRouting, isNull);
      expect(change.recommendedStrategy, isNull);
    });

    test('repeats what a planner judged, and recommends its choice', () {
      final change = PlanChangeView.of(
        factoryItem(
          proposals: [
            proposal(
              assessmentState: 'assessed',
              assessment: assessed(
                recommendation: 'follow_up',
                strategy: 'hold',
              ),
            ),
          ],
        ),
      )!;
      expect(change.assessmentWords, contains('follow-up'));
      expect(change.assessmentWords, contains('holds until idle'));
      expect(change.recommendedRouting, 'follow_up');
      expect(change.recommendedStrategy, 'hold');
    });
  });

  group('the change waiting for the person', () {
    FactoryItemStatus pendingStatus({String id = 'rev-1'}) =>
        FactoryItemStatus.fromJson({
          ...personStatus('item-1').toJson(),
          'pendingRevision': {
            'id': id,
            'version': 3,
            'baseRevision': 1,
            'baseHash': 'hash-1',
            'candidateHash': 'candidate-$id',
            'createdBy': 'marshal',
            'createdAt': '2026-12-15T11:00:00Z',
            'status': 'proposed',
          },
        });

    test('is named by the status when the item is a summary', () {
      // The Floor's list reads summaries, which carry no proposals.
      final waiting = planChangeWaitingOn(factoryItem(), pendingStatus());
      expect(waiting?.createdBy, 'marshal');
      expect(waiting?.createdAt, DateTime.utc(2026, 12, 15, 11));
    });

    test('is named by the journal when there is no status', () {
      final waiting = planChangeWaitingOn(
        factoryItem(proposals: [proposal()]),
        null,
      );
      expect(waiting?.createdBy, 'studio');
    });

    test('is gone once answered, though the status still names it', () {
      for (final status in ['authorized', 'rejected', 'superseded']) {
        expect(
          planChangeWaitingOn(
            factoryItem(proposals: [proposal(status: status)]),
            pendingStatus(),
          ),
          isNull,
          reason: status,
        );
      }
    });

    test('is a newer change the journal at hand does not hold yet', () {
      final waiting = planChangeWaitingOn(
        factoryItem(proposals: [proposal(status: 'rejected')]),
        pendingStatus(id: 'rev-2'),
      );
      expect(waiting?.createdBy, 'marshal');
    });

    test('is none without a change, or on a closed item', () {
      expect(planChangeWaitingOn(factoryItem(), null), isNull);
      expect(
        planChangeWaitingOn(factoryItem(state: 'closed'), pendingStatus()),
        isNull,
      );
    });

    test('names the row of a summary item too', () {
      final statuses = {('strix', 'item-1'): pendingStatus()};
      final orders = buildFloorModel(
        items: [(host: 'strix', item: factoryItem(state: 'ready'))],
        independentAgents: const [],
        hosts: const <HostCapacity>[],
        needsYouCount: 0,
        readyPullCount: 0,
        statuses: statuses,
      ).allOrders;
      final you = floorListGroups(
        orders,
        statuses,
        FloorGrouping.waitingOn,
        now,
      ).first;
      expect(you.title, 'Waiting on you');
      expect(you.rows.single.nowLine, planChangeWaitingLabel);
    });
  });

  group('the Floor row', () {
    test('says a plan change waits for you, and opens it', () {
      final orders = ordersOf([
        (
          host: 'strix',
          item: factoryItem(state: 'ready', proposals: [proposal()]),
        ),
      ]);
      // A ready item with a plan change is not ready to merge: the change
      // decides what the work is, so the person's move is the decision.
      final groups = floorListGroups(
        orders,
        {('strix', 'item-1'): personStatus('item-1')},
        FloorGrouping.waitingOn,
        now,
      );
      final you = groups.first;
      expect(you.title, 'Waiting on you');
      expect(you.rows.single.nowLine, planChangeWaitingLabel);
      expect(you.rows.single.action, 'Open');
    });

    test('leaves a ready item with no plan change in Ready to merge', () {
      final orders = ordersOf([
        (host: 'strix', item: factoryItem(state: 'ready')),
      ]);
      final groups = floorListGroups(
        orders,
        {('strix', 'item-1'): personStatus('item-1')},
        FloorGrouping.waitingOn,
        now,
      );
      final ready = groups.firstWhere(
        (group) => group.key == floorReadyGroupKey,
      );
      expect(ready.rows.single.order.item.id, 'item-1');
    });

    test('keeps an authorized plan change out of Waiting on you', () {
      // Only a change still waiting for the person is their move; one they
      // authorized is the change's own, applying at the next step.
      final orders = ordersOf([
        (
          host: 'strix',
          item: factoryItem(
            state: 'ready',
            proposals: [proposal(status: 'authorized')],
          ),
        ),
      ]);
      final groups = floorListGroups(
        orders,
        {('strix', 'item-1'): personStatus('item-1')},
        FloorGrouping.waitingOn,
        now,
      );
      final ready = groups.firstWhere(
        (group) => group.key == floorReadyGroupKey,
      );
      expect(ready.rows.single.order.item.id, 'item-1');
    });
  });

  group('the choices an authorization names', () {
    test('each says what it does in a sentence', () {
      for (final routing in ['amend', 'follow_up']) {
        expect(planRoutingSentence(routing), isNotEmpty);
        expect(planRoutingLabel(routing), isNotEmpty);
      }
      for (final strategy in ['wait_safe', 'interrupt', 'hold']) {
        expect(planStrategySentence(strategy), isNotEmpty);
        expect(planStrategyLabel(strategy), isNotEmpty);
      }
    });

    test('defaults to amend and wait for a safe point', () {
      expect(planChangeDefaultRouting, 'amend');
      expect(planChangeDefaultStrategy, 'wait_safe');
    });
  });

  test('a plan that says nothing new has no changed lines', () {
    const plan = '## Task 1\nRead it.\n';
    expect(planChangeDiff(plan, plan), isEmpty);
  });
}
