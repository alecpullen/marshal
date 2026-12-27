import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart' as contract;
import 'package:marshal_app/src/client/host.dart';
import 'package:marshal_app/src/model/factory_priority.dart';
import 'package:marshal_app/src/model/floor_list_model.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/floor_timeline_model.dart';
import 'package:marshal_app/src/model/overview_model.dart';
import 'package:marshal_app/src/model/queue_model.dart';
import 'package:marshal_app/src/model/thread_ref.dart';
import 'package:marshal_app/src/ui/floor/floor_factory_view.dart';
import 'package:marshal_app/src/ui/floor/floor_graph.dart';
import 'package:marshal_app/src/ui/floor/floor_list.dart';
import 'package:marshal_app/src/ui/floor/floor_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/floor_list.dart';
import '../../support/kit.dart';
import 'rack_fixture.dart';

/// Work is one list (work-one-list N1–N11): the queue inside the list, the
/// sets, the lanes, Factory view as its own page, the phone page and the old
/// links.
void main() {
  final now = DateTime.utc(2026, 12, 12, 9, 35);

  contract.FactoryItem queued(
    String id,
    String title, {
    List<String> needs = const [],
  }) => factoryItem(
    id: id,
    title: title,
    state: 'queued',
    project: '/home/u/marshal',
    repo: 'acme/marshal',
    needs: needs,
  );

  QueueRow row(
    contract.FactoryItem item, {
    required String rank,
    String waiting = 'lane',
    List<String> on = const [],
    bool lane = false,
    String? priority,
  }) => QueueRow(
    entry: contract.FactoryQueueEntry.fromJson({
      'itemId': item.id,
      'rank': rank,
      'lane': lane,
      'waiting': waiting,
      'on': on,
      'priority': priority ?? 'normal',
      'effectivePriority': priority ?? 'normal',
    }),
    item: item,
    on: on,
  );

  contract.FactoryQueueNext nextOf(
    contract.FactoryItem item, {
    bool started = false,
  }) => contract.FactoryQueueNext.fromJson({
    'itemId': item.id,
    'step': 'spawn_implementer',
    'started': started,
    'effectivePriority': 'normal',
  });

  FloorModel modelOf({
    required List<contract.FactoryItem> items,
    required List<QueueRow> rows,
    List<contract.FactoryQueueNext>? next,
    Map<(String, String), contract.FactoryItemStatus> statuses = const {},
    int lanes = 2,
    int held = 0,
    List<HealthRow> health = const [],
  }) => buildFloorModel(
    items: [for (final item in items) (host: 'studio-box', item: item)],
    independentAgents: const [],
    hosts: [
      HostCapacity(
        host: 'studio-box',
        reach: HostReach.live,
        lastContact: now,
        threads: items.length,
        needsYou: 0,
      ),
    ],
    needsYouCount: 0,
    readyPullCount: 0,
    queueRows: rows,
    lanes: lanes,
    held: held,
    queueHost: 'studio-box',
    queueNext: next,
    queueFree: lanes - held,
    statuses: statuses,
    health: health,
    now: now,
  );

  /// Three queued items in the queue's claim order.
  FloorModel queuedFloor({String? firstPriority}) {
    final a = queued('wo-a', 'First queued order');
    final b = queued('wo-b', 'Second queued order');
    final c = queued('wo-c', 'Third queued order');
    return modelOf(
      items: [a, b, c],
      rows: [
        row(a, rank: 'a0', priority: firstPriority),
        row(b, rank: 'a1'),
        row(c, rank: 'a2'),
      ],
      next: [nextOf(a), nextOf(b), nextOf(c)],
    );
  }

  Future<void> settle(WidgetTester tester) async {
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 350));
  }

  group('the list is the queue', () {
    testWidgets('the list has no grouping tabs and no view switch', (
      tester,
    ) async {
      await pumpKit(
        tester,
        FloorScreen(model: queuedFloor(), now: now),
        width: 1440,
        height: 900,
      );
      expect(find.text('3 open'), findsOneWidget);
      expect(find.text('Programme'), findsNothing);
      expect(find.text('Stage'), findsNothing);
      expect(find.text('Items'), findsNothing);
      expect(find.text('Timeline'), findsNothing);
      expect(find.text('Queue'), findsNothing);
    });

    testWidgets('a refused move is said under Queued, in words', (
      tester,
    ) async {
      await pumpKit(
        tester,
        FloorScreen(
          model: queuedFloor(),
          now: now,
          queueMoveFailure:
              'That order is already at the top of its tier right now',
        ),
        width: 1440,
        height: 900,
      );
      expect(
        find.textContaining(
          'The work item was not moved: That order is already at the top of '
          'its tier right now',
        ),
        findsOneWidget,
      );
    });

    testWidgets('a failed queue read leaves the rows, with no numbers', (
      tester,
    ) async {
      await pumpKit(
        tester,
        FloorScreen(
          model: queuedFloor(),
          now: now,
          queueState: StateKind.error,
          onRetryQueue: () {},
        ),
        width: 1440,
        height: 900,
      );
      expect(find.text('The run order could not be read'), findsOneWidget);
      expect(find.text('Try again'), findsOneWidget);
      expect(find.text('First queued order'), findsOneWidget);
      expect(find.byWidgetPredicate((w) => w is RankTarget), findsNothing);
    });

    testWidgets('dragging the second queued row onto the first asks to rank '
        'it before', (tester) async {
      final moves = <(String, {String? before, String? after})>[];
      await pumpKit(
        tester,
        FloorScreen(
          model: queuedFloor(),
          now: now,
          onMoveQueueRow: (id, {before, after}) =>
              moves.add((id, before: before, after: after)),
        ),
        width: 1440,
        height: 900,
      );
      final target = tester
          .widgetList<
            RankTarget<
              ({String host, String id, int number, FactoryPriority tier})
            >
          >(
            find.ancestor(
              of: find.text('First queued order'),
              matching: find.byWidgetPredicate((w) => w is RankTarget),
            ),
          )
          .first;
      target.onDrop((
        host: 'studio-box',
        id: 'wo-b',
        number: 2,
        tier: FactoryPriority.normal,
      ));
      expect(moves, hasLength(1));
      expect(moves.single.$1, 'wo-b');
      expect(moves.single.before, 'wo-a');
      expect(moves.single.after, isNull);
    });

    testWidgets('a row of another tier is not a target', (tester) async {
      await pumpKit(
        tester,
        FloorScreen(
          model: queuedFloor(firstPriority: 'urgent'),
          now: now,
          onMoveQueueRow: (_, {before, after}) {},
        ),
        width: 1440,
        height: 900,
      );
      // The second row (normal tier) is not accepted by the first (urgent).
      final target = tester
          .widgetList<
            RankTarget<
              ({String host, String id, int number, FactoryPriority tier})
            >
          >(
            find.ancestor(
              of: find.text('First queued order'),
              matching: find.byWidgetPredicate((w) => w is RankTarget),
            ),
          )
          .first;
      expect(
        target.accepts((
          host: 'studio-box',
          id: 'wo-b',
          number: 2,
          tier: FactoryPriority.normal,
        )),
        isFalse,
      );
      expect(
        target.accepts((
          host: 'studio-box',
          id: 'wo-b',
          number: 2,
          tier: FactoryPriority.urgent,
        )),
        isTrue,
      );
    });

    testWidgets('move up and move down rank a row without a pointer', (
      tester,
    ) async {
      final moves = <(String, {String? before, String? after})>[];
      await pumpKit(
        tester,
        FloorScreen(
          model: queuedFloor(),
          now: now,
          onMoveQueueRow: (id, {before, after}) =>
              moves.add((id, before: before, after: after)),
        ),
        width: 1440,
        height: 900,
      );
      await tester.tap(find.byTooltip('More actions for Second queued order'));
      await settle(tester);
      await tester.tap(find.text('Move up'));
      await settle(tester);
      expect(moves.single.$1, 'wo-b');
      expect(moves.single.before, 'wo-a');

      moves.clear();
      await tester.tap(find.byTooltip('More actions for Second queued order'));
      await settle(tester);
      await tester.tap(find.text('Move down'));
      await settle(tester);
      expect(moves.single.$1, 'wo-b');
      expect(moves.single.after, 'wo-c');
    });

    testWidgets('a row that waits opens what it waits for from its menu', (
      tester,
    ) async {
      final base = factoryItem(
        id: 'wo-base',
        title: 'Base order',
        state: 'ready',
        project: '/home/u/marshal',
      );
      final stacked = queued(
        'wo-stacked',
        'Stacked order',
        needs: const ['wo-base'],
      );
      final opened = <(String, String)>[];
      final model = modelOf(
        items: [base, stacked],
        rows: [
          row(base, rank: 'a0', waiting: 'worker', on: const []),
          row(stacked, rank: 'a1', waiting: 'need', on: [base.id]),
        ],
        next: [nextOf(stacked)],
        statuses: {
          ('studio-box', stacked.id): factoryStatusOf(
            stacked.id,
            waitingOn: 'need',
          ),
        },
      );
      await pumpKit(
        tester,
        FloorScreen(
          model: model,
          now: now,
          onSelectOrder: (host, id) => opened.add((host, id)),
        ),
        width: 1440,
        height: 900,
      );
      await tester.tap(find.byTooltip('More actions for Stacked order'));
      await settle(tester);
      expect(find.text('Open Base order'), findsOneWidget);
      await tester.tap(find.text('Open Base order'));
      await settle(tester);
      expect(opened, contains(('studio-box', 'wo-base')));
    });
  });

  group('sets', () {
    contract.FactoryItem inSet(
      String id,
      String title,
      String submissionId, {
      int position = 1,
      int size = 2,
    }) => factoryItem(
      id: id,
      title: title,
      state: 'queued',
      project: '/home/u/marshal',
      submission: contract.FactorySubmissionRef.fromJson({
        'id': submissionId,
        'title': 'Intake labels',
        'position': position,
        'size': size,
      }),
    );

    FloorModel setFloor() {
      final one = inSet('wo-s1', 'Wire the labels', 'sub-1');
      final two = inSet('wo-s2', 'Draw the labels', 'sub-1', position: 2);
      final other = queued('wo-other', 'Tidy the build scripts');
      return modelOf(
        items: [one, two, other],
        rows: [
          row(one, rank: 'a0'),
          row(two, rank: 'a1'),
          row(other, rank: 'a2'),
        ],
        next: [nextOf(one), nextOf(two), nextOf(other)],
      );
    }

    testWidgets("a set's tag filters the list, and clearing it shows "
        'everything', (tester) async {
      final model = setFloor();
      await pumpKit(
        tester,
        FloorScreen(model: model, now: now),
        width: 1440,
        height: 900,
      );
      // The tag sits at each set row's end; pressing it filters.
      expect(find.text('Tidy the build scripts'), findsOneWidget);
      await tester.tap(find.text('Intake labels').first);
      await settle(tester);
      expect(find.textContaining('Intake labels ·'), findsOneWidget);
      expect(find.text('Tidy the build scripts'), findsNothing);
      await tester.tap(find.byTooltip('Show every item'));
      await settle(tester);
      expect(find.text('Tidy the build scripts'), findsOneWidget);
    });

    testWidgets('opening an item keeps the set filter', (tester) async {
      final model = setFloor();
      final sets = floorSetsOf([...model.allOrders, ...model.pausedOrders]);
      await pumpKit(
        tester,
        FloorScreen(
          model: model,
          now: now,
          initialSet: sets.first,
          onSelectOrder: (_, _) {},
        ),
        width: 1440,
        height: 900,
      );
      await tester.tap(find.text('Wire the labels'));
      await settle(tester);
      expect(find.textContaining('Intake labels ·'), findsOneWidget);
      expect(find.text('Tidy the build scripts'), findsNothing);
    });

    testWidgets('filtering to a set drops the groups it empties', (
      tester,
    ) async {
      final model = setFloor();
      final sets = floorSetsOf([...model.allOrders, ...model.pausedOrders]);
      await pumpKit(
        tester,
        FloorScreen(model: model, now: now, initialSet: sets.first),
        width: 1440,
        height: 900,
      );
      expect(find.text('Tidy the build scripts'), findsNothing);
      expect(find.text('Wire the labels'), findsOneWidget);
      expect(find.text('Draw the labels'), findsOneWidget);
    });
  });

  group('Factory view', () {
    FloorModel graphFloor() {
      final base = factoryItem(
        id: 'wo-base',
        title: 'Base order',
        state: 'ready',
        project: '/home/u/marshal',
      );
      final stacked = queued(
        'wo-stacked',
        'Stacked order',
        needs: const ['wo-base'],
      );
      return modelOf(
        items: [base, stacked],
        rows: [
          row(base, rank: 'a0', waiting: 'worker', on: const []),
          row(stacked, rank: 'a1', waiting: 'need', on: [base.id]),
        ],
        next: [nextOf(stacked)],
        statuses: {
          ('studio-box', stacked.id): factoryStatusOf(
            stacked.id,
            waitingOn: 'need',
          ),
        },
      );
    }

    testWidgets('factory view shows the timeline and the graph and no tabs', (
      tester,
    ) async {
      final model = graphFloor();
      await pumpKit(
        tester,
        FloorScreen(
          model: model,
          now: now,
          factoryView: true,
          timelineGroups: floorTimelineRows(
            model.allOrders,
            (_, _) => null,
            FloorRange.twelveHours,
            now,
            (_, _) {},
          ),
        ),
        width: 1440,
        height: 900,
      );
      expect(find.byType(FloorFactoryView), findsOneWidget);
      expect(find.text('Timeline'), findsWidgets);
      expect(find.text('What waits for what'), findsOneWidget);
      expect(find.text('Items'), findsNothing);
      expect(find.text('Queue'), findsNothing);
      expect(find.byType(FloorList), findsNothing);
    });

    testWidgets('a failed timeline leaves the graph on screen', (tester) async {
      final model = graphFloor();
      await pumpKit(
        tester,
        FloorScreen(
          model: model,
          now: now,
          factoryView: true,
          timelineState: StateKind.error,
          timelineDetail: 'The item timelines could not be read.',
        ),
        width: 1440,
        height: 900,
      );
      expect(find.byType(FloorFactoryView), findsOneWidget);
      expect(find.byType(FloorGraph), findsOneWidget);
      expect(find.text('What waits for what'), findsOneWidget);
      expect(find.text('Stacked order'), findsWidgets);
    });

    testWidgets('opening an item from factory view shows it in the list', (
      tester,
    ) async {
      await pumpKit(
        tester,
        FloorScreen(
          model: graphFloor(),
          now: now,
          factoryView: true,
          onSelectOrder: (_, _) {},
        ),
        width: 1440,
        height: 900,
      );
      expect(find.byType(FloorFactoryView), findsOneWidget);
      tester
          .widget<FloorGraph>(find.byType(FloorGraph))
          .onOpenOrder
          ?.call('studio-box', 'wo-stacked');
      await settle(tester);
      expect(find.byType(FloorFactoryView), findsNothing);
      expect(find.byType(FloorList), findsOneWidget);
      expect(find.text('Stacked order'), findsWidgets);
    });

    testWidgets('the button and the path both lead back', (tester) async {
      await pumpKit(
        tester,
        FloorScreen(model: graphFloor(), now: now, factoryView: true),
        width: 1440,
        height: 900,
      );
      expect(find.byType(FloorFactoryView), findsOneWidget);
      // The selected Factory view button on the bar returns to the list.
      await tester.tap(find.widgetWithText(Btn, 'Factory view'));
      await settle(tester);
      expect(find.byType(FloorFactoryView), findsNothing);
      expect(find.byType(FloorList), findsOneWidget);
    });

    testWidgets('closing factory view stops the timeline reads', (
      tester,
    ) async {
      final views = <FloorView>[];
      await pumpKit(
        tester,
        FloorScreen(
          model: graphFloor(),
          now: now,
          factoryView: true,
          onViewChanged: views.add,
        ),
        width: 1440,
        height: 900,
      );
      await settle(tester);
      expect(views, isNotEmpty);
      expect(views.last, FloorView.factory);
      await tester.tap(find.widgetWithText(Btn, 'Factory view'));
      await settle(tester);
      expect(views.last, FloorView.list);
    });

    testWidgets('an item that joins factory view asks for its timeline', (
      tester,
    ) async {
      var reads = 0;
      final model = graphFloor();
      await pumpKit(
        tester,
        FloorScreen(
          model: model,
          now: now,
          factoryView: true,
          timelineItems: const {},
          onTimelineItems: () => reads++,
        ),
        width: 1440,
        height: 900,
      );
      await settle(tester);
      expect(reads, 0);
      await pumpKit(
        tester,
        FloorScreen(
          model: model,
          now: now,
          factoryView: true,
          timelineItems: const {('studio-box', 'wo-base')},
          onTimelineItems: () => reads++,
        ),
        width: 1440,
        height: 900,
      );
      await settle(tester);
      expect(reads, 1);
    });

    testWidgets('an item that leaves asks for nothing', (tester) async {
      var reads = 0;
      final model = graphFloor();
      await pumpKit(
        tester,
        FloorScreen(
          model: model,
          now: now,
          factoryView: true,
          timelineItems: const {('studio-box', 'wo-base')},
          onTimelineItems: () => reads++,
        ),
        width: 1440,
        height: 900,
      );
      await settle(tester);
      await pumpKit(
        tester,
        FloorScreen(
          model: model,
          now: now,
          factoryView: true,
          timelineItems: const {},
          onTimelineItems: () => reads++,
        ),
        width: 1440,
        height: 900,
      );
      await settle(tester);
      expect(reads, 0);
    });

    testWidgets('an item that joins the list asks for nothing', (tester) async {
      var reads = 0;
      final model = graphFloor();
      await pumpKit(
        tester,
        FloorScreen(
          model: model,
          now: now,
          timelineItems: const {},
          onTimelineItems: () => reads++,
        ),
        width: 1440,
        height: 900,
      );
      await settle(tester);
      await pumpKit(
        tester,
        FloorScreen(
          model: model,
          now: now,
          timelineItems: const {('studio-box', 'wo-base')},
          onTimelineItems: () => reads++,
        ),
        width: 1440,
        height: 900,
      );
      await settle(tester);
      expect(reads, 0);
    });

    testWidgets('the workers panel has one row for each lane', (tester) async {
      await pumpKit(
        tester,
        FloorScreen(
          model: busyRackFloor(now: now),
          now: now,
          foldOverrides: const {'workers': false, 'rack': false},
        ),
        width: 1440,
        height: 900,
      );
      final rack = tester.widget<WorkerRack>(find.byType(WorkerRack));
      final slots = [for (final g in rack.groups) ...g.slots];
      final lanes = slots.where((s) => s.laneNumber != null).toList();
      expect(lanes, hasLength(4), reason: 'four lanes, one row each');
      expect([for (final lane in lanes) lane.laneNumber], [1, 2, 3, 4]);
      // The empty lane says it is free.
      expect(lanes.where((s) => s.stateWord == 'Free'), hasLength(1));
    });

    testWidgets('a worker in a lane is one row that opens its transcript and '
        'its subagents', (tester) async {
      final opened = <(String, String)>[];
      final asked = <(String, String, int)>[];
      final item = factoryItem(
        id: 'wo-run',
        title: 'Running order',
        state: 'implementing',
        project: '/home/u/marshal',
        repo: 'acme/marshal',
        workers: [factoryWorker(agentId: 'ag-1', role: 'implementer')],
      );
      final model = buildFloorModel(
        items: [(host: 'studio-box', item: item)],
        independentAgents: const [],
        hosts: [
          HostCapacity(
            host: 'studio-box',
            reach: HostReach.live,
            lastContact: now,
            threads: 1,
            needsYou: 0,
          ),
        ],
        needsYouCount: 0,
        readyPullCount: 0,
        queueRows: [
          QueueRow(
            entry: contract.FactoryQueueEntry.fromJson({
              'itemId': item.id,
              'rank': 'a0',
              'lane': true,
              'waiting': 'lane',
              'on': const [],
              'priority': 'normal',
              'effectivePriority': 'normal',
            }),
            item: item,
            on: const [],
          ),
        ],
        lanes: 1,
        held: 1,
        queueHost: 'studio-box',
        workerAgents: [
          threadFor(
            'studio-box',
            agent(
              id: 'ag-1',
              project: '/home/u/marshal',
              status: contract.AgentState.agentRunning,
              lastActive: now.subtract(const Duration(minutes: 2)),
              subagents: [
                contract.WorkerSubagent.fromJson({
                  'id': 7,
                  'label': 'scout',
                  'status': 'running',
                  'drillable': true,
                }),
              ],
            ),
          ),
        ],
        now: now,
      );
      await pumpKit(
        tester,
        FloorScreen(
          model: model,
          now: now,
          foldOverrides: const {'workers': false, 'rack': false},
          onOpenTranscript: (host, id) => opened.add((host, id)),
          onOpenSubagent: (host, id, child) => asked.add((host, id, child)),
        ),
        width: 1440,
        height: 900,
      );
      final rack = tester.widget<WorkerRack>(find.byType(WorkerRack));
      final slots = [for (final g in rack.groups) ...g.slots];
      final lane = slots.singleWhere((s) => s.laneNumber != null);
      expect(lane.laneNumber, 1);
      expect(
        slots.where((s) => s.laneNumber != null),
        hasLength(1),
        reason: 'one row',
      );
      expect(lane.onTap, isNotNull);
      lane.onTap!();
      expect(opened, [('studio-box', 'ag-1')]);
      expect(lane.children, hasLength(1));
      expect(lane.onToggleChildren, isNotNull);
      lane.onToggleChildren!();
      await settle(tester);
      final rebuilt = tester.widget<WorkerRack>(find.byType(WorkerRack));
      final openLane = [for (final g in rebuilt.groups) ...g.slots]
          .singleWhere((s) => s.laneNumber != null);
      expect(openLane.childrenOpen, isTrue);
      openLane.children.first.onTap!();
      expect(asked, [('studio-box', 'ag-1', 7)]);
    });

    testWidgets('a stuck factory says so', (tester) async {
      await pumpKit(
        tester,
        FloorScreen(
          model: queuedFloor(),
          now: now,
          health: const FloorHealthLine(
            scheduler: 'stuck',
            lostNow: 0,
            lanesBusy: 1,
            lanes: 2,
            lostRecent: Duration.zero,
          ),
        ),
        width: 1440,
        height: 900,
      );
      expect(find.text('Stuck'), findsOneWidget);
    });

    testWidgets('a running factory says nothing above the list', (
      tester,
    ) async {
      await pumpKit(
        tester,
        FloorScreen(
          model: queuedFloor(),
          now: now,
          health: const FloorHealthLine(
            scheduler: 'running',
            lostNow: 0,
            lanesBusy: 1,
            lanes: 2,
            lostRecent: Duration.zero,
          ),
        ),
        width: 1440,
        height: 900,
      );
      expect(find.byType(FloorHealthBar), findsOneWidget);
      expect(
        tester
            .widget<FloorHealthBar>(find.byType(FloorHealthBar))
            .health
            .scheduler,
        'running',
      );
      expect(find.textContaining('All lanes are busy'), findsNothing);
    });
  });

  group('the phone', () {
    testWidgets('a phone has a title, a list and no tabs', (tester) async {
      await pumpKit(
        tester,
        FloorScreen(model: queuedFloor(), now: now),
        width: 390,
        height: 900,
      );
      expect(find.text('Work'), findsOneWidget);
      expect(find.textContaining('3 open'), findsOneWidget);
      expect(find.text('First queued order'), findsOneWidget);
      expect(find.text('Items'), findsNothing);
      expect(find.text('Timeline'), findsNothing);
      expect(find.text('Queue'), findsNothing);
    });

    testWidgets("the phone's menu opens the filter, the factory view and the "
        'controls', (tester) async {
      await pumpKit(
        tester,
        FloorScreen(model: queuedFloor(), now: now, onPause: (_) async {}),
        width: 390,
        height: 900,
      );
      await tester.tap(find.byTooltip('More floor actions'));
      await settle(tester);
      expect(find.text('Filter'), findsOneWidget);
      expect(find.text('Factory view'), findsOneWidget);
      expect(find.text('Factory controls'), findsOneWidget);
    });

    testWidgets("a phone's factory view goes back to the list by its link", (
      tester,
    ) async {
      final views = <FloorView>[];
      await pumpKit(
        tester,
        FloorScreen(
          model: queuedFloor(),
          now: now,
          factoryView: true,
          onViewChanged: views.add,
        ),
        width: 390,
        height: 900,
      );
      await settle(tester);
      expect(find.byType(FloorFactoryView), findsOneWidget);
      final link = find.byType(BackLink);
      expect(link, findsOneWidget);
      await tester.tap(link);
      await settle(tester);
      expect(find.byType(FloorFactoryView), findsNothing);
      expect(find.byType(FloorList), findsOneWidget);
      expect(views.last, FloorView.list);
    });

    testWidgets('holding a queued phone row offers its moves', (tester) async {
      var moved = '';
      await pumpKit(
        tester,
        FloorScreen(
          model: queuedFloor(),
          now: now,
          onMoveQueueRow: (id, {before, after}) => moved = id,
          onMoveQueueRowTop: (_) async {},
        ),
        width: 390,
        height: 900,
      );
      await tester.longPress(find.text('Second queued order'));
      await settle(tester);
      expect(find.text('Move up'), findsOneWidget);
      expect(find.text('Move down'), findsOneWidget);
      expect(find.text('Move to top'), findsOneWidget);
      await tester.tap(find.text('Move up'));
      await settle(tester);
      expect(moved, 'wo-b');
    });
  });
}
