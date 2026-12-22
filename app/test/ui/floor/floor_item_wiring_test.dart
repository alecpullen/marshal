import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart' hide CheckState;
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/floor_list_model.dart'
    show floorFoldedPreference, floorFoldedValue, planChangeWaitingLabel;
import 'package:marshal_app/src/model/inbox_model.dart';
import 'package:marshal_app/src/model/queue_model.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/work_item_model.dart' show stopLabel;
import 'package:marshal_app/src/ui/factory/plan_change_card.dart';
import 'package:marshal_app/src/ui/factory/stop_confirm.dart';
import 'package:marshal_app/src/ui/floor/floor_item_view.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/shell/shell.dart';

import '../../model/support.dart';
import '../../support/fake_services.dart';

import 'package:marshal_app/src/model/place.dart';

/// The Floor's item surface, through the Studio's real wiring: the item a
/// person opens must carry everything the work item page gives the same item —
/// its edges and its asks — or the two surfaces disagree about one item.
///
/// Lets the Studio's real round trips run: a pump advances the widget-side
/// futures and the delay gives the in-process bridge its time.
Future<void> settle(WidgetTester tester) async {
  for (var i = 0; i < 8; i++) {
    await tester.pump();
    await tester.runAsync(
      () => Future<void>.delayed(const Duration(milliseconds: 30)),
    );
  }
  await tester.pump();
}

void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  /// A stop decision on known findings, which is what draws the card that
  /// offers **Stop**.
  FactoryDecision stopDecision() => FactoryDecision.fromJson({
    'id': 'decision-1',
    'kind': 'not_converging',
    'question': '',
    'reason': 'the rounds stopped falling',
    'effectId': 'effect-1',
    'createdAt': '2026-11-17T09:40:00Z',
  });

  /// An item holding that stop, its one round reviewed and its checks passed.
  FactoryItem stoppedItem() => factoryItem(
    id: 'wo-a',
    title: 'Factory reliability 2',
    state: 'needs_input',
    project: '/home/u/marshal',
    approvals: [factoryApproval()],
    decision: stopDecision(),
    rounds: [
      factoryRound(
        review: factoryReview(
          findings: [
            factoryFinding(severity: 'should-fix', title: 'a finding'),
          ],
        ),
        ci: factoryCI(checks: [factoryCheck()]),
      ),
    ],
  );

  /// A draft written against the stopped item, which is what "Needed by"
  /// names.
  FactoryItem dependentItem() => factoryItem(
    id: 'wo-b',
    title: 'Ship worker rack slots',
    state: 'queued',
    project: '/home/u/marshal',
    needs: ['wo-a'],
  );

  /// One plan change waiting for the person, as the journal holds it: what the
  /// Floor's item view draws its card for (studio polish 4, R18).
  FactoryRevisionProposal planProposal() => FactoryRevisionProposal.fromJson({
    'id': 'rev-1',
    'version': 3,
    'baseRevision': 1,
    'baseHash': 'hash-1',
    'plan': '## Task 1\nRead the item.\n## Task 2\nShip it later.\n',
    'spec': 'Ship the worker rack slots.',
    'candidateHash': 'candidate-rev-1',
    'createdBy': 'studio',
    'autoAssess': true,
    'status': 'awaiting_authorization',
    'assessmentState': 'unavailable',
    'createdAt': '2026-11-17T09:40:00Z',
    'updatedAt': '2026-11-17T09:40:00Z',
  });

  /// An item whose plan change waits for the person: the same item the work
  /// item page draws its card for.
  FactoryItem planChangeItem() => factoryItem(
    id: 'wo-c',
    title: 'Change the plan of the rack slots',
    state: 'needs_input',
    project: '/home/u/marshal',
    decision: stopDecision(),
    proposals: [planProposal()],
  );

  Future<ModelFixture> pumpStudio(
    WidgetTester tester, {
    List<FactoryItem>? items,
  }) async {
    tester.view.physicalSize = const Size(1440, 900);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);

    final fixture = (await tester.runAsync(
      () => ModelFixture.start([
        FixtureHost(
          name: 'local',
          projects: [project('/home/u/marshal')],
          factoryItems: items ?? [stoppedItem(), dependentItem()],
        ),
      ], now: now),
    ))!;
    await tester.runAsync(() => fixture.refresh());
    final factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    addTearDown(factory.dispose);
    await tester.runAsync(() => factory.refresh('local'));
    final queue = QueueModel(
      fixture.registry,
      factory,
      host: 'local',
      now: fixture.clock.now,
    );
    addTearDown(queue.dispose);
    final inbox = InboxModel(
      fixture.store,
      client: fixture.clientFor,
      factory: factory,
    );
    addTearDown(inbox.dispose);

    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: Studio(
          services: fakeServices(
            store: fixture.store,
            inbox: inbox,
            factory: factory,
            queueFor: (_) => queue,
            readPreference: (key) => switch (key) {
              floorFoldedPreference => floorFoldedValue(const {
                'rack': false,
                'rack:parked': false,
              }),
              // Pinned, so the item is the panel these tests read
              // (floor-attention D6).
              floorPinnedPreference => 'true',
              _ => null,
            },
            threadStore: (thread) => StackStore.seeded(
              StackSnapshot(
                sessionID: thread.id,
                rev: 0,
                roots: const [],
                nodes: const [],
              ),
            ),
          ),
          initialPlace: const Place.floor(),
        ),
      ),
    );
    await settle(tester);
    return fixture;
  }

  testWidgets('the panel names what needs the item, and that row opens it', (
    tester,
  ) async {
    await pumpStudio(tester);

    // "Needed by" is read from the host's items, which the Floor's item view
    // must be given for the section to exist at all: without them the same
    // item showed no edges on the Floor and both on its own page.
    final panel = find.byType(FloorItemView);
    expect(panel, findsOneWidget);
    expect(
      find.descendant(of: panel, matching: find.text('Needed by')),
      findsOneWidget,
    );
    final dependent = find.descendant(
      of: panel,
      matching: find.text('Ship worker rack slots'),
    );
    expect(dependent, findsOneWidget);

    // Tapping it swaps the panel to that item, which now names this one as a
    // need: one row per edge, in the same view (D5).
    await tester.ensureVisible(dependent);
    await tester.tap(dependent);
    await settle(tester);
    final swapped = find.byType(FloorItemView);
    expect(
      find.descendant(of: swapped, matching: find.text('Needed by')),
      findsNothing,
    );
    expect(
      find.descendant(
        of: swapped,
        matching: find.text('Factory reliability 2'),
      ),
      findsOneWidget,
    );
  });

  testWidgets('Stop in the Floor\'s ask asks before it stops anything', (
    tester,
  ) async {
    final fixture = await pumpStudio(tester);
    final reads = fixture.requests('local').length;

    await tester.tap(
      find.descendant(
        of: find.byType(FloorItemView),
        matching: find.text(stopLabel),
      ),
    );
    await tester.pump();
    await tester.pump();

    // The sheet the work item page puts in front of the same control, and
    // nothing sent yet (§9).
    expect(find.text(stopWorkTitle), findsOneWidget);
    expect(
      fixture
          .requests('local')
          .skip(reads)
          .where((request) => request.method == 'POST'),
      isEmpty,
    );

    await tester.tap(find.widgetWithText(Btn, stopWorkConfirmLabel));
    await settle(tester);

    // Confirmed, the stop travels: the item's own command route, once.
    final posts = fixture
        .requests('local')
        .skip(reads)
        .where((request) => request.method == 'POST')
        .toList();
    expect(posts, isNotEmpty);
    expect(posts.first.uri, contains('wo-a'));
  });

  testWidgets('the Floor\'s item view is wired to the plan change', (
    tester,
  ) async {
    final fixture = await pumpStudio(tester, items: [planChangeItem()]);

    final panel = find.byType(FloorItemView);
    expect(panel, findsOneWidget);

    // The card the work item page draws is drawn here too, with the same
    // title, and the shell wired its commands to the same store calls
    // (studio polish 4, R18).
    expect(
      find.descendant(of: panel, matching: find.byType(PlanChangeCard)),
      findsOneWidget,
    );
    expect(
      find.descendant(of: panel, matching: find.text(planChangeWaitingLabel)),
      findsOneWidget,
    );
    expect(
      tester.widget<FloorItemView>(panel).onAuthorizePlanChange,
      isNotNull,
    );

    // Authorizing from the card sends the item's own revision command, naming
    // the exact proposal, version and candidate the person read.
    final reads = fixture.requests('local').length;
    final authorize = find.descendant(
      of: find.byType(PlanChangeCard),
      matching: find.text('Authorize'),
    );
    await tester.ensureVisible(authorize);
    await tester.tap(authorize);
    await settle(tester);
    await tester.tap(find.text('Authorize').last);
    await settle(tester);

    final posts = fixture
        .requests('local')
        .skip(reads)
        .where((request) => request.method == 'POST')
        .toList();
    expect(posts, isNotEmpty);
    expect(posts.first.uri, contains('wo-c'));
    expect(posts.first.body, contains('revision_authorize'));
  });
}
