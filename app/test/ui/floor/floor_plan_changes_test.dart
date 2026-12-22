import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/floor_list_model.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/overview_model.dart';
import 'package:marshal_app/src/ui/floor/floor_list.dart';
import 'package:marshal_app/src/ui/floor/floor_plan_changes.dart';
import 'package:marshal_app/src/ui/floor/floor_screen.dart';

import '../../model/support.dart';
import '../../support/kit.dart';

/// The card for plan changes waiting for the person, at the top of the Floor.
void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  FactoryItem itemOf(
    String id,
    String title, {
    String state = 'implementing',
    String project = '/home/u/marshal',
    String? proposal,
  }) => factoryItem(
    id: id,
    title: title,
    state: state,
    project: project,
    proposals: [
      if (proposal != null)
        FactoryRevisionProposal.fromJson({
          'id': 'rev-$id',
          'version': 1,
          'baseRevision': 1,
          'baseHash': 'hash',
          'plan': 'A new plan.',
          'spec': '',
          'candidateHash': 'candidate',
          'createdBy': 'studio',
          'autoAssess': false,
          'status': proposal,
          'assessmentState': 'not_requested',
          'createdAt': '2026-11-17T11:00:00Z',
          'updatedAt': '2026-11-17T11:00:00Z',
        }),
    ],
  );

  /// The status of an item whose change has waited [minutes].
  FactoryItemStatus pending(String id, {int minutes = 20}) =>
      FactoryItemStatus.fromJson({
        'itemId': id,
        'retryNeedsRounds': false,
        'unpushed': 0,
        'unpushedKnown': false,
        'observedAt': '2026-11-17T12:00:00Z',
        'waitingOn': 'person',
        'waitingSince': '2026-11-17T11:00:00Z',
        'pendingRevision': {
          'id': 'rev-$id',
          'version': 1,
          'baseRevision': 1,
          'baseHash': 'hash',
          'candidateHash': 'candidate',
          'createdBy': 'marshal',
          'createdAt': now
              .subtract(Duration(minutes: minutes))
              .toIso8601String(),
          'status': 'proposed',
        },
      });

  Future<List<(String, String)>> pumpFloor(
    WidgetTester tester,
    List<({String host, FactoryItem item})> items,
    Map<String, FactoryItemStatus> statuses, {
    bool paused = false,
    String? projectFilter,
    double width = 1440,
  }) async {
    final opened = <(String, String)>[];
    final byKey = {
      for (final entry in items)
        (entry.host, entry.item.id): ?statuses[entry.item.id],
    };
    final model = buildFloorModel(
      items: items,
      independentAgents: const [],
      hosts: const <HostCapacity>[],
      needsYouCount: 0,
      readyPullCount: 0,
      queueHost: 'local',
      statuses: byKey,
      paused: paused,
      projectFilter: projectFilter,
      now: now,
    );
    await pumpKit(
      tester,
      FloorScreen(
        model: model,
        now: now,
        groups: floorListGroups(
          model.allOrders,
          byKey,
          FloorGrouping.waitingOn,
          now,
        ),
        onNewWorkOrder: () {},
        onApproveTogether: (_) {},
        onSelectOrder: (host, id) => opened.add((host, id)),
      ),
      width: width,
      height: 1200,
    );
    return opened;
  }

  ({String host, FactoryItem item}) local(FactoryItem item) =>
      (host: 'local', item: item);

  final card = find.byType(PlanChangesCard);
  Finder inCard(String text) =>
      find.descendant(of: card, matching: find.text(text));

  testWidgets('no plan change draws no card', (tester) async {
    await pumpFloor(tester, [local(itemOf('a', 'Alpha'))], {});
    expect(card, findsNothing);
  });

  testWidgets('one change names its item and who proposed it, and opens it', (
    tester,
  ) async {
    final opened = await pumpFloor(
      tester,
      [local(itemOf('a', 'Alpha')), local(itemOf('b', 'Beta'))],
      {'b': pending('b')},
    );
    expect(inCard('Plan change to review: Beta'), findsOneWidget);
    expect(inCard('Proposed by marshal'), findsOneWidget);
    expect(inCard('waiting 20m'), findsOneWidget);
    // The row in Waiting on you stays.
    expect(
      find.descendant(
        of: find.byType(FloorList),
        matching: find.text(planChangeWaitingLabel),
      ),
      findsOneWidget,
    );
    await tester.tap(find.text('Review the change'));
    await tester.pump();
    expect(opened, [('local', 'b')]);
  });

  testWidgets('several changes are one card whose links open each item', (
    tester,
  ) async {
    final opened = await pumpFloor(
      tester,
      [local(itemOf('a', 'Alpha')), local(itemOf('b', 'Beta'))],
      {'a': pending('a', minutes: 5), 'b': pending('b', minutes: 40)},
    );
    expect(card, findsOneWidget);
    expect(inCard('2 plan changes to review'), findsOneWidget);
    // The age is the longest wait, and that item comes first.
    expect(inCard('waiting 40m'), findsOneWidget);
    expect(
      tester.getTopLeft(inCard('Beta')).dy,
      lessThan(tester.getTopLeft(inCard('Alpha')).dy),
    );
    await tester.tap(inCard('Alpha'));
    await tester.pump();
    expect(opened, [('local', 'a')]);
  });

  testWidgets('a long list is bounded and counts the rest', (tester) async {
    final ids = [for (var n = 0; n < planChangesShown + 2; n++) 'i$n'];
    await pumpFloor(
      tester,
      [for (final id in ids) local(itemOf(id, 'Item $id'))],
      {for (final id in ids) id: pending(id)},
    );
    expect(inCard('7 plan changes to review'), findsOneWidget);
    expect(inCard('Item i4'), findsOneWidget);
    expect(inCard('Item i5'), findsNothing);
    expect(inCard('and 2 more'), findsOneWidget);
  });

  testWidgets('an answered change is not drawn, though its status lags', (
    tester,
  ) async {
    for (final status in ['authorized', 'rejected', 'superseded']) {
      await pumpFloor(
        tester,
        [local(itemOf('a', 'Alpha', proposal: status))],
        {'a': pending('a')},
      );
      expect(card, findsNothing, reason: status);
    }
  });

  testWidgets('a paused factory still lets the person review', (tester) async {
    final opened = await pumpFloor(
      tester,
      [local(itemOf('a', 'Alpha'))],
      {'a': pending('a')},
      paused: true,
    );
    await tester.tap(find.text('Review the change'));
    await tester.pump();
    expect(opened, [('local', 'a')]);
  });

  testWidgets('the card follows the queue host and the project filter', (
    tester,
  ) async {
    await pumpFloor(
      tester,
      [
        local(itemOf('a', 'Alpha')),
        local(itemOf('b', 'Beta', project: '/home/u/other')),
        (host: 'elsewhere', item: itemOf('c', 'Gamma')),
      ],
      {'a': pending('a'), 'b': pending('b'), 'c': pending('c')},
      projectFilter: 'marshal',
    );
    expect(inCard('Plan change to review: Alpha'), findsOneWidget);
  });

  testWidgets('drafts come first, then the plan changes', (tester) async {
    await pumpFloor(
      tester,
      [
        local(itemOf('d', 'A draft', state: 'draft')),
        local(itemOf('a', 'Alpha')),
      ],
      {'a': pending('a')},
      width: 390,
    );
    final draft = find.text('1 draft to approve');
    expect(draft, findsOneWidget);
    expect(tester.getTopLeft(draft).dy, lessThan(tester.getTopLeft(card).dy));
    expect(tester.takeException(), isNull);
  });
}
