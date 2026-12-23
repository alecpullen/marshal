import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/host.dart';
import 'package:marshal_app/src/model/factory_priority.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/overview_model.dart';
import 'package:marshal_app/src/model/queue_model.dart';
import 'package:marshal_app/src/ui/floor/floor_list.dart';
import 'package:marshal_app/src/ui/floor/floor_queue.dart';
import 'package:marshal_app/src/ui/floor/floor_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/kit.dart';

/// One order as the queue lists it: the fixture's own item, its place, and
/// why the scheduler is holding it back.
FactoryItem order(
  String id, {
  String? title,
  String state = 'queued',
  List<String> needs = const [],
  List<String> notAlongside = const [],
}) {
  final json = factoryItem(
    id: id,
    title: title ?? 'Order $id',
    state: state,
  ).toJson();
  if (needs.isNotEmpty) json['needs'] = needs;
  if (notAlongside.isNotEmpty) json['notAlongside'] = notAlongside;
  return FactoryItem.fromJson(json);
}

QueueRow row(
  FactoryItem item, {
  String? rank,
  bool lane = false,
  String? waiting,
  List<String> on = const [],
  String? priority,
  String? effectivePriority,
  String? inheritedFrom,
  Map<String, Object?> extra = const {},
}) {
  final entry = <String, Object?>{
    'itemId': item.id,
    'rank': rank,
    'lane': lane,
    'waiting': waiting,
    'on': on,
    'priority': ?priority,
    'effectivePriority': ?effectivePriority,
    'inheritedFrom': ?inheritedFrom,
    ...extra,
  };
  return QueueRow(
    entry: FactoryQueueEntry.fromJson(entry),
    item: item,
    on: on,
    inheritedFromTitle: inheritedFrom == null ? null : 'The donor title',
  );
}

void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  FloorModel floor({
    int lanes = 2,
    int held = 1,
    List<QueueRow> rows = const [],
    List<FactoryQueueNext>? queueNext,
    int? queueFree,
    Map<(String, String), FactoryItemStatus> statuses = const {},
    Map<String, int> hostLanes = const {},
    List<FactoryHostCapacity> hostCapacities = const [],
  }) => buildFloorModel(
    items: [
      for (final entry in rows)
        if (entry.item != null) (host: 'studio-box', item: entry.item!),
    ],
    independentAgents: const [],
    hosts: [
      HostCapacity(
        host: 'studio-box',
        reach: HostReach.live,
        lastContact: now,
        threads: rows.length,
        needsYou: 0,
      ),
    ],
    needsYouCount: 0,
    readyPullCount: 0,
    queueRows: rows,
    lanes: lanes,
    held: held,
    queueHost: 'studio-box',
    queueNext: queueNext,
    queueFree: queueFree,
    statuses: statuses,
    hostLanes: hostLanes,
    hostCapacities: hostCapacities,
    now: now,
  );

  FactoryItemStatus statusOf(String id, {DateTime? since}) =>
      FactoryItemStatus.fromJson({
        'itemId': id,
        'waitingOn': 'worker',
        'waitingSince': since?.toIso8601String() ?? '',
        'retryNeedsRounds': false,
        'unpushed': 0,
        'unpushedKnown': false,
        'observedAt': '',
      });

  FactoryQueueNext nextEntry(
    String id, {
    String step = 'spawn_implementer',
    bool started = false,
    String effectivePriority = 'normal',
  }) => FactoryQueueNext.fromJson({
    'itemId': id,
    'step': step,
    'started': started,
    'effectivePriority': effectivePriority,
  });

  Widget screen(
    FloorModel model, {
    VoidCallback? onRetryQueue,
    void Function(String, {String? before, String? after})? onMove,
    void Function(String itemID, FactoryPriority priority)? onSetPriority,
    void Function(String itemID)? onMoveToTop,
    void Function(String itemID)? onMoveToBottom,
    void Function(String host, String id)? onOpenOrder,
    FloorQueueView view = FloorQueueView.waiting,
    String? moveFailure,
  }) => FloorScreen(
    model: model,
    now: now,
    foldOverrides: const {'rack': true},
    showQueue: true,
    initialQueueView: view,
    onSelectOrder: onOpenOrder ?? (_, _) {},
    onRetryQueue: onRetryQueue,
    onMoveQueueRow: onMove,
    onSetQueuePriority: onSetPriority,
    onMoveQueueRowTop: onMoveToTop,
    onMoveQueueRowBottom: onMoveToBottom,
    queueMoveFailure: moveFailure,
  );

  testWidgets('lanes fill the rack', (tester) async {
    final model = floor(
      lanes: 3,
      held: 1,
      rows: [
        row(order('wo-1', title: 'Held order'), rank: 'a0', lane: true),
        row(order('wo-2'), rank: 'a1', waiting: 'lane'),
      ],
    );

    await pumpKit(
      tester,
      FloorScreen(model: model, now: now, foldOverrides: const {'rack': true}),
      width: 1440,
      height: 900,
    );

    final slots = tester.widget<WorkerRack>(find.byType(WorkerRack)).slots;
    expect(slots.first.slotCode, 'L1');
    expect(slots.first.role, 'Held order');
    expect(slots.first.status, Status.running);
    // The lanes after the one an order holds are drawn empty, not left out.
    expect(slots[1].slotCode, 'L2');
    expect(slots[1].role, 'Empty');
    expect(slots[1].status, Status.idle);
    expect(slots[2].slotCode, 'L3');
    expect(slots[2].role, 'Empty');

    // The lane count is in the host's capacity line.
    expect(
      hasTip(
        tester,
        find.text('studio-box 2'),
        'studio-box (live): 2 threads, 3 lanes (1 held)',
      ),
      isTrue,
    );
  });

  testWidgets('each waiting order says why', (tester) async {
    final needed = order('wo-1', title: 'Prioritize intake queue labels');
    final model = floor(
      rows: [
        row(needed, rank: 'a0', lane: true),
        row(order('wo-2'), rank: 'a1', waiting: 'lane'),
        row(order('wo-3'), rank: 'a2', waiting: 'need', on: [needed.id]),
        row(
          order('wo-4'),
          rank: 'a3',
          waiting: 'not_alongside',
          on: [needed.id],
        ),
        row(order('wo-5'), rank: 'a4', waiting: 'ci'),
        row(order('wo-6'), rank: 'a5', waiting: 'person'),
      ],
    );

    await pumpKit(tester, screen(model), width: 1440, height: 900);

    expect(find.text('Waiting for a lane'), findsOneWidget);
    expect(
      find.text('Waiting for Prioritize intake queue labels'),
      findsOneWidget,
    );
    expect(
      find.text(
        'Waiting for Prioritize intake queue labels to finish (not run alongside)',
      ),
      findsOneWidget,
    );
    expect(find.text('Waiting for CI'), findsOneWidget);
    expect(find.text('Waiting for you'), findsOneWidget);
  });

  testWidgets('moving a row ranks it', (tester) async {
    final moves = <(String, String?, String?)>[];
    final first = order('wo-1', title: 'First order');
    final second = order('wo-2', title: 'Second order');
    final model = floor(
      rows: [
        row(first, rank: 'a0', waiting: 'lane'),
        row(second, rank: 'a1', waiting: 'lane'),
      ],
    );

    await pumpKit(
      tester,
      screen(
        model,
        onMove: (id, {before, after}) => moves.add((id, before, after)),
      ),
      width: 1440,
      height: 900,
    );

    // The first waiting row's Move down puts it after the row below it.
    await tester.tap(find.byIcon(Glyphs.chevron_down).first);
    await tester.pump();

    expect(moves, [(first.id, null, second.id)]);
  });

  testWidgets('the queue draws needs between orders', (tester) async {
    final needed = order('wo-1', title: 'Base order', state: 'ready');
    final dependent = order('wo-2', title: 'Stacked order', needs: [needed.id]);
    final apart = order(
      'wo-3',
      title: 'Apart order',
      notAlongside: [needed.id],
    );
    final model = floor(
      rows: [
        row(needed, rank: 'a0', lane: true),
        row(dependent, rank: 'a1', waiting: 'need', on: [needed.id]),
        row(apart, rank: 'a2', waiting: 'not_alongside', on: [needed.id]),
      ],
    );

    await pumpKit(
      tester,
      screen(model, view: FloorQueueView.graph),
      width: 1440,
      height: 900,
    );

    final canvas = tester.widget<DagCanvas>(find.byType(DagCanvas));
    // Column order (factory queue page D3): the root and its not-alongside
    // partner share the first column; the order that needs it comes next.
    expect(canvas.nodes.map((node) => node.id), [
      needed.id,
      apart.id,
      dependent.id,
    ]);
    // A need runs from the order needed to the order waiting on it, and it is
    // drawn solid; a not-alongside pair is the faint line.
    final need = canvas.edges.singleWhere((e) => e.to == dependent.id);
    expect(need.from, needed.id);
    expect(need.status, Status.ready);
    final alongside = canvas.edges.singleWhere((e) => e.status == Status.idle);
    expect({alongside.from, alongside.to}, {needed.id, apart.id});
  });

  testWidgets('a failed read keeps the last queue on screen', (tester) async {
    final model = floor(
      rows: [
        row(
          order('wo-1', title: 'Running order', state: 'implementing'),
          rank: 'a0',
          lane: true,
        ),
        row(order('wo-2'), rank: 'a1', waiting: 'lane'),
      ],
    );

    await pumpKit(
      tester,
      FloorScreen(
        model: model,
        now: now,
        foldOverrides: const {'rack': true},
        showQueue: true,
        queueState: StateKind.stale,
        queueDetail: 'queue is down',
        queueStaleAge: '1m',
        onSelectOrder: (_, _) {},
      ),
      width: 1440,
      height: 900,
    );

    expect(find.text('Last updated 1m ago'), findsOneWidget);
    expect(find.text('queue is down'), findsOneWidget);
    expect(find.text('Running order'), findsNothing);
    expect(find.text('Order wo-2'), findsOneWidget);
    expect(find.byType(RankedList), findsOneWidget);
  });

  testWidgets('a host without the queue says so', (tester) async {
    final model = buildFloorModel(
      items: [(host: 'build-arm', item: order('wo-1', title: 'Read the item'))],
      independentAgents: const [],
      hosts: [
        HostCapacity(
          host: 'build-arm',
          reach: HostReach.live,
          lastContact: now,
          threads: 1,
          needsYou: 0,
        ),
      ],
      needsYouCount: 0,
      readyPullCount: 0,
      queueHost: 'build-arm',
    );

    await pumpKit(
      tester,
      FloorScreen(
        model: model,
        now: now,
        foldOverrides: const {'rack': true},
        showQueue: true,
        queueState: StateKind.unavailable,
      ),
      width: 1440,
      height: 900,
    );

    expect(find.text('build-arm is unreachable'), findsOneWidget);
    expect(find.byType(RankedList), findsNothing);
    expect(find.byType(DagCanvas), findsNothing);
  });

  testWidgets('a queue with nothing waiting says so in words', (tester) async {
    // A lane held and nothing behind it: the queue is read and empty.
    final model = floor(
      rows: [
        row(
          order('wo-1', title: 'Running order', state: 'implementing'),
          rank: 'a0',
          lane: true,
        ),
      ],
    );

    await pumpKit(tester, screen(model), width: 1440, height: 900);

    expect(find.text('Nothing is queued'), findsOneWidget);
    expect(find.byType(RankedList), findsNothing);
  });

  testWidgets('the list returns from the queue through the header', (
    tester,
  ) async {
    final model = floor(
      rows: [row(order('wo-1'), rank: 'a0', waiting: 'lane')],
    );

    await pumpKit(tester, screen(model), width: 1440, height: 900);
    expect(find.byType(RankedList), findsOneWidget);

    await tester.tap(find.text('List'));
    await tester.pump();

    expect(find.byType(FloorList), findsOneWidget);
    expect(find.byType(RankedList), findsNothing);
  });

  testWidgets('an unprioritized queue draws no tier headers', (tester) async {
    final model = floor(
      rows: [
        row(order('wo-1'), rank: 'a0', waiting: 'lane'),
        row(order('wo-2'), rank: 'a1', waiting: 'lane'),
      ],
    );

    await pumpKit(tester, screen(model), width: 1440, height: 900);

    expect(find.text('Urgent'), findsNothing);
    expect(find.text('High'), findsNothing);
    expect(find.text('Normal'), findsNothing);
    expect(find.text('Low'), findsNothing);
  });

  testWidgets('mixed priorities show tier headers, omitting empty tiers', (
    tester,
  ) async {
    final model = floor(
      rows: [
        row(
          order('wo-1'),
          rank: 'a0',
          waiting: 'lane',
          priority: 'urgent',
          effectivePriority: 'urgent',
        ),
        row(
          order('wo-2'),
          rank: 'a1',
          waiting: 'lane',
          priority: 'normal',
          effectivePriority: 'normal',
        ),
        row(
          order('wo-3'),
          rank: 'a2',
          waiting: 'lane',
          priority: 'low',
          effectivePriority: 'low',
        ),
      ],
    );

    await pumpKit(tester, screen(model), width: 1440, height: 900);

    expect(find.widgetWithText(Label, 'Urgent'), findsOneWidget);
    expect(find.widgetWithText(Label, 'High'), findsNothing);
    expect(find.widgetWithText(Label, 'Normal'), findsOneWidget);
    expect(find.widgetWithText(Label, 'Low'), findsOneWidget);
  });

  testWidgets('choosing a tier in the row menu calls onSetPriority', (
    tester,
  ) async {
    final picked = <(String, FactoryPriority)>[];
    final model = floor(
      rows: [row(order('wo-1'), rank: 'a0', waiting: 'lane')],
    );

    await pumpKit(
      tester,
      screen(
        model,
        onSetPriority: (id, priority) => picked.add((id, priority)),
      ),
      width: 1440,
      height: 900,
    );

    // The row's anchor shows the current tier; tap it to open the menu.
    await tester.tap(find.text('Normal'));
    await tester.pump();
    await tester.tap(find.text('Low'));
    await tester.pump();

    expect(picked, [('wo-1', FactoryPriority.low)]);
  });

  testWidgets('a refused move says why above the queue', (tester) async {
    final model = floor(
      rows: [row(order('wo-1'), rank: 'a0', waiting: 'lane')],
    );

    await pumpKit(
      tester,
      screen(
        model,
        moveFailure:
            'item wo-1 inherits urgent priority from wo-9 (Fix); lower wo-9 '
            'or drop its need first',
        onSetPriority: (_, _) {},
      ),
      width: 1440,
      height: 900,
    );

    expect(
      find.text(
        'The work item was not moved: item wo-1 inherits urgent priority from '
        'wo-9 (Fix); lower wo-9 or drop its need first',
      ),
      findsOneWidget,
    );
  });

  testWidgets('opens on waiting work and switches sections without scrolling', (
    tester,
  ) async {
    final held = order('wo-1', title: 'Held order', state: 'implementing');
    final needed = order('wo-2', title: 'Native apps 1', state: 'ready');
    final queued = order('wo-3', title: 'Queued order');
    final blocked = order('wo-4', title: 'Blocked order', needs: [needed.id]);
    final model = floor(
      rows: [
        row(held, rank: 'a0', lane: true),
        row(needed, rank: 'a1', lane: true),
        row(queued, rank: 'a2', waiting: 'lane'),
        row(blocked, rank: 'a3', waiting: 'need', on: [needed.id]),
      ],
      queueNext: [nextEntry(queued.id)],
      queueFree: 1,
    );

    await pumpKit(tester, screen(model), width: 1440, height: 900);

    expect(find.byType(RankedList), findsOneWidget);
    expect(find.text('Held order'), findsNothing);
    expect(find.byType(DagCanvas), findsNothing);

    await tester.tap(find.text('Up next'));
    await tester.pump();
    expect(find.text('Queued order'), findsOneWidget);
    expect(find.byType(RankedList), findsNothing);

    await tester.tap(find.text('Blocked'));
    await tester.pump();
    expect(find.text('Blocked order'), findsOneWidget);

    await tester.tap(find.text('Lanes'));
    await tester.pump();
    expect(find.text('Held order'), findsOneWidget);

    await tester.tap(find.text('Graph'));
    await tester.pump();
    expect(find.byType(DagCanvas), findsOneWidget);

    await tester.tap(find.text('Waiting'));
    await tester.pump();
    expect(find.byType(RankedList), findsOneWidget);
    expect(find.byType(DagCanvas), findsNothing);
  });

  testWidgets('lanes rows name the holder and free lanes say so', (
    tester,
  ) async {
    final opened = <(String, String)>[];
    final model = floor(
      lanes: 2,
      held: 1,
      rows: [
        row(
          order('wo-1', title: 'Held order', state: 'implementing'),
          rank: 'a0',
          lane: true,
        ),
      ],
      statuses: {
        ('studio-box', 'wo-1'): statusOf(
          'wo-1',
          since: now.subtract(const Duration(minutes: 20)),
        ),
      },
    );

    await pumpKit(
      tester,
      screen(
        model,
        view: FloorQueueView.lanes,
        onOpenOrder: (host, id) => opened.add((host, id)),
      ),
      width: 1440,
      height: 900,
    );

    expect(find.text('L1'), findsOneWidget);
    expect(find.text('L2'), findsOneWidget);
    expect(find.text('implementing · 20m'), findsOneWidget);
    expect(find.text('Free'), findsOneWidget);

    await tester.tap(
      find
          .descendant(
            of: find.byType(FloorQueue),
            matching: find.text('Held order'),
          )
          .first,
    );
    await tester.pump();
    expect(opened, [('studio-box', 'wo-1')]);
  });

  testWidgets('free lanes share one row', (tester) async {
    final model = floor(
      lanes: 16,
      held: 1,
      rows: [row(order('wo-1', title: 'Held order'), rank: 'a0', lane: true)],
    );
    await pumpKit(
      tester,
      screen(model, view: FloorQueueView.lanes),
      width: 390,
      height: 900,
    );

    expect(find.text('15 free'), findsOneWidget);
    expect(find.widgetWithText(Pill, 'L16'), findsOneWidget);
    expect(find.text('Held order'), findsWidgets);
    expect(tester.takeException(), isNull);
  });

  testWidgets('Up next names the step and tier, and opens its item', (
    tester,
  ) async {
    final opened = <(String, String)>[];
    final urgent = order('wo-1', title: 'Fix the sign-in redirect');
    final review = order('wo-2', title: 'Telemetry chips');
    final model = floor(
      lanes: 2,
      held: 0,
      rows: [
        row(urgent, rank: 'a0', waiting: 'lane', effectivePriority: 'urgent'),
        row(review, rank: 'a1', waiting: 'lane'),
      ],
      queueFree: 1,
      queueNext: [
        nextEntry(
          urgent.id,
          step: 'spawn_implementer',
          effectivePriority: 'urgent',
        ),
        nextEntry(review.id, step: 'resume_reviewer', started: true),
      ],
    );

    await pumpKit(
      tester,
      screen(
        model,
        view: FloorQueueView.next,
        onOpenOrder: (host, id) => opened.add((host, id)),
      ),
      width: 1440,
      height: 900,
    );

    expect(find.text('starts fresh'), findsOneWidget);
    expect(find.text('resumes for review'), findsOneWidget);
    expect(find.text('Urgent'), findsOneWidget);
    expect(find.text('next pass'), findsOneWidget);
    expect(find.text('when a lane frees'), findsOneWidget);

    await tester.tap(
      find
          .descendant(
            of: find.byType(FloorQueue),
            matching: find.text('Fix the sign-in redirect'),
          )
          .first,
    );
    await tester.pump();
    expect(opened, [('studio-box', 'wo-1')]);
  });

  testWidgets('a blocked row links to the item it waits on', (tester) async {
    final opened = <(String, String)>[];
    final needed = order('wo-1', title: 'Native apps 1', state: 'ready');
    final blocked = order('wo-2', title: 'Wire the labels');
    final model = floor(
      rows: [
        row(needed, rank: 'a0'),
        row(blocked, rank: 'a1', waiting: 'need', on: [needed.id]),
      ],
    );

    await pumpKit(
      tester,
      screen(
        model,
        view: FloorQueueView.blocked,
        onOpenOrder: (host, id) => opened.add((host, id)),
      ),
      width: 1440,
      height: 900,
    );

    expect(find.text('Starts when Native apps 1 is ready'), findsOneWidget);

    await tester.tap(find.text('Open Native apps 1'));
    await tester.pump();
    expect(opened, [('studio-box', 'wo-1')]);
  });

  testWidgets('an old daemon without Next explains the missing claim order', (
    tester,
  ) async {
    final model = floor(
      rows: [row(order('wo-1'), rank: 'a0', waiting: 'lane')],
      queueNext: null,
    );

    await pumpKit(tester, screen(model), width: 1440, height: 900);

    await tester.tap(find.text('Up next'));
    await tester.pump();
    expect(
      find.text('This host does not report what starts next.'),
      findsOneWidget,
    );
  });

  testWidgets('the row menu carries Move to top and Move to bottom', (
    tester,
  ) async {
    final tops = <String>[];
    final bottoms = <String>[];
    final model = floor(
      rows: [
        row(order('wo-1'), rank: 'a0', waiting: 'lane'),
        row(order('wo-2'), rank: 'a1', waiting: 'lane'),
      ],
    );

    await pumpKit(
      tester,
      screen(model, onMoveToTop: tops.add, onMoveToBottom: bottoms.add),
      width: 1440,
      height: 900,
    );

    // With move callbacks and no priority callback the row still opens a
    // menu, naming the tier it sits in and the two moves beside it.
    await tester.tap(find.text('Normal').first);
    await tester.pump();
    expect(find.text('Move to top'), findsOneWidget);
    expect(find.text('Move to bottom'), findsOneWidget);
    await tester.tap(find.text('Move to top'));
    await tester.pump();
    expect(tops, ['wo-1']);

    await tester.tap(find.text('Normal').first);
    await tester.pump();
    await tester.tap(find.text('Move to bottom'));
    await tester.pump();
    expect(bottoms, ['wo-1']);
  });

  testWidgets('a large Order graph renders only when selected', (tester) async {
    final model = floor(
      lanes: 25,
      held: 0,
      rows: [
        row(
          order('wo-0', title: 'Order 0'),
          rank: 'a0',
          waiting: 'lane',
        ),
        for (var i = 1; i < 21; i++)
          row(
            order('wo-$i', title: 'Order $i', needs: ['wo-0']),
            rank: 'a$i',
            waiting: 'need',
            on: ['wo-0'],
          ),
      ],
      queueNext: const [],
      queueFree: 25,
    );

    await pumpKit(tester, screen(model), width: 1440, height: 900);
    expect(find.byType(DagCanvas), findsNothing);

    final waypoint = find.text('Order 18');
    await tester.ensureVisible(waypoint);
    await tester.pump();
    final before = tester.getTopLeft(waypoint).dy;
    expect(find.text('Graph').hitTestable(), findsOneWidget);

    await tester.tap(find.text('Graph'));
    await tester.pump();
    expect(find.byType(DagCanvas), findsOneWidget);

    await tester.tap(find.text('Waiting'));
    await tester.pump();
    await tester.pump();
    expect(tester.getTopLeft(waypoint).dy, closeTo(before, 1));
  });

  testWidgets('orders linked to nothing are chips above the graph', (
    tester,
  ) async {
    final opened = <(String, String)>[];
    final needed = order('wo-1', title: 'Base order', state: 'ready');
    final dependent = order('wo-2', title: 'Stacked order', needs: [needed.id]);
    final lonely = order('wo-3', title: 'Standalone order');
    final model = floor(
      rows: [
        row(needed, rank: 'a0', lane: true),
        row(dependent, rank: 'a1', waiting: 'need', on: [needed.id]),
        row(lonely, rank: 'a2', waiting: 'lane'),
      ],
    );

    await pumpKit(
      tester,
      screen(
        model,
        view: FloorQueueView.graph,
        onOpenOrder: (host, id) => opened.add((host, id)),
      ),
      width: 1440,
      height: 1400,
    );

    // The order with no needs and no dependents is not a node: it is a chip
    // under "Not linked to anything", and the chip opens its item.
    expect(find.text('Not linked to anything'), findsOneWidget);
    final canvas = tester.widget<DagCanvas>(find.byType(DagCanvas));
    expect(canvas.nodes.map((node) => node.id), [needed.id, dependent.id]);
    expect(canvas.nodes.map((node) => node.statusWord), ['Running', 'Blocked']);

    await tester.tap(find.widgetWithText(Btn, 'Standalone order'));
    await tester.pump();
    expect(opened, [('studio-box', lonely.id)]);

    tester.view.physicalSize = const Size(Layout.phone, 844);
    await tester.pump();
    expect(
      tester.getTopLeft(find.byType(DagCanvas)).dy,
      lessThan(tester.getTopLeft(find.text('Not linked to anything')).dy),
    );
  });

  testWidgets('a phone row picks the chain; wide it opens the item', (
    tester,
  ) async {
    final opened = <(String, String)>[];
    final base = order('wo-1', title: 'Base order', state: 'ready');
    final stacked = order('wo-2', title: 'Stacked order', needs: [base.id]);
    final model = floor(
      rows: [
        row(base, rank: 'a0', lane: true),
        row(stacked, rank: 'a1', waiting: 'need', on: [base.id]),
      ],
      queueNext: [nextEntry(stacked.id)],
      queueFree: 1,
    );

    await pumpKit(
      tester,
      screen(model, onOpenOrder: (host, id) => opened.add((host, id))),
      width: Layout.phone,
      height: 2400,
    );

    await tester.tap(find.text('Graph'));
    await tester.pump();
    expect(find.text('Pick an item to see its chain'), findsOneWidget);
    expect(find.text('Choose a work item'), findsOneWidget);

    // A linked row in Up next takes a phone straight to its chain.
    await tester.tap(find.text('Up next'));
    await tester.pump();
    await tester.tap(find.text('Stacked order').first);
    await tester.pump();
    expect(opened, isEmpty);
    expect(find.text('Pick an item to see its chain'), findsNothing);
    final canvas = tester.widget<DagCanvas>(find.byType(DagCanvas));
    expect(canvas.selected, stacked.id);
    expect(canvas.nodes.singleWhere((n) => n.id == stacked.id).chain, {
      base.id,
      stacked.id,
    });

    // On a wider screen the same row opens its item.
    await tester.pumpWidget(const SizedBox.shrink());
    await pumpKit(
      tester,
      screen(model, onOpenOrder: (host, id) => opened.add((host, id))),
      width: 1440,
      height: 900,
    );
    await tester.tap(find.text('Stacked order').first);
    await tester.pump();
    expect(opened, [('studio-box', stacked.id)]);

    // In the band just above Layout.narrow the row opens its item and the
    // canvas is wide, so the two never disagree about which one is narrow.
    await tester.pumpWidget(const SizedBox.shrink());
    await pumpKit(
      tester,
      screen(model, onOpenOrder: (host, id) => opened.add((host, id))),
      width: 780,
      height: 1200,
    );
    expect(find.text('Pick an item to see its chain'), findsNothing);
    await tester.tap(find.text('Stacked order').first);
    await tester.pump();
    expect(opened, [('studio-box', stacked.id), ('studio-box', stacked.id)]);
  });

  testWidgets('a phone pick opens a chain in a large Order graph', (
    tester,
  ) async {
    final opened = <(String, String)>[];
    final model = floor(
      lanes: 25,
      held: 0,
      rows: [
        row(
          order('wo-0', title: 'Order 0'),
          rank: 'a0',
          waiting: 'lane',
        ),
        for (var i = 1; i < 21; i++)
          row(
            order('wo-$i', title: 'Order $i', needs: ['wo-0']),
            rank: 'a$i',
            waiting: 'need',
            on: ['wo-0'],
          ),
      ],
      queueNext: const [],
      queueFree: 25,
    );

    await pumpKit(
      tester,
      screen(model, onOpenOrder: (host, id) => opened.add((host, id))),
      width: Layout.phone,
      height: 900,
    );
    expect(find.byType(DagCanvas), findsNothing);

    // Picking a row leaves the waiting list and shows its chain.
    await tester.scrollUntilVisible(
      find.text('Order 20').first,
      400,
      scrollable: find.byType(Scrollable).first,
    );
    await tester.pump();
    await tester.tap(find.text('Order 20').first);
    await tester.pump();
    expect(opened, isEmpty);
    expect(find.byType(DagCanvas), findsOneWidget);
    final canvas = tester.widget<DagCanvas>(find.byType(DagCanvas));
    expect(canvas.selected, 'wo-20');
  });

  testWidgets('a phone tap on an item linked to nothing opens it', (
    tester,
  ) async {
    final opened = <(String, String)>[];
    final base = order('wo-1', title: 'Base order', state: 'ready');
    final stacked = order('wo-2', title: 'Stacked order', needs: [base.id]);
    final lonely = order('wo-3', title: 'Standalone order');
    final model = floor(
      rows: [
        row(base, rank: 'a0', lane: true),
        row(stacked, rank: 'a1', waiting: 'need', on: [base.id]),
        row(lonely, rank: 'a2', waiting: 'lane'),
      ],
    );

    await pumpKit(
      tester,
      screen(model, onOpenOrder: (host, id) => opened.add((host, id))),
      width: Layout.phone,
      height: 2400,
    );
    // The isolated item has no node to draw a chain from, so its row opens
    // it, as its chip does.
    await tester.tap(find.text('Standalone order').first);
    await tester.pump();
    expect(opened, [('studio-box', lonely.id)]);
  });

  testWidgets('the lanes view groups the rack by host, with one unreachable', (
    tester,
  ) async {
    FactoryItem placed(String id, String host, String title) =>
        FactoryItem.fromJson({
          ...order(id, title: title).toJson(),
          'placement': {
            'instanceId': 'inst-$host',
            'name': host,
            'at': '2026-11-17T09:00:00Z',
          },
        });
    final strix = placed('wo-1', 'strix', 'Strix order');
    final mac = placed('wo-2', 'mac', 'Mac order');
    final model = floor(
      lanes: 3,
      held: 1,
      rows: [
        row(strix, rank: 'a0', lane: true),
        row(mac, rank: 'a1', waiting: 'unreachable'),
      ],
      hostLanes: const {'strix': 1, 'mac': 2},
      hostCapacities: [
        FactoryHostCapacity.fromJson({
          'host': 'strix',
          'instanceId': 'inst-strix',
          'slotLimit': 4,
          'freeSlots': 2,
          'freeDisk': 12 * 1024 * 1024 * 1024,
          'diskKnown': true,
          'memoryAvailable': 8 * 1024 * 1024 * 1024,
          'observedAt': '2026-11-17T10:00:00Z',
        }),
      ],
      statuses: {
        ('studio-box', 'wo-2'): FactoryItemStatus.fromJson({
          'itemId': 'wo-2',
          'waitingOn': 'unreachable',
          'waitingSince': '2026-11-17T11:00:00Z',
          'retryNeedsRounds': false,
          'unpushed': 0,
          'unpushedKnown': false,
          'observedAt': '2026-11-17T11:00:00Z',
          'hostReach': {'host': 'mac', 'since': '2026-11-17T11:00:00Z'},
        }),
      },
    );

    await pumpKit(
      tester,
      screen(model, view: FloorQueueView.lanes),
      width: 1440,
      height: 900,
    );

    // Each group is headed by its host's name, reachability and capacity.
    expect(find.text('strix'), findsOneWidget);
    expect(find.text('mac'), findsOneWidget);
    expect(find.text('Reachable'), findsOneWidget);
    expect(find.textContaining('Unreachable since'), findsOneWidget);
    expect(find.textContaining('2 free slots'), findsOneWidget);
    // Each host's lanes are in its own numbering, and a lane a host's order
    // holds names that order: the mac's order waits rather than holding one.
    expect(find.text('L1'), findsWidgets);
    expect(find.text('Strix order'), findsOneWidget);
    expect(find.text('Mac order'), findsNothing);
    expect(find.text('2 lanes · none held'), findsOneWidget);
  });
}
