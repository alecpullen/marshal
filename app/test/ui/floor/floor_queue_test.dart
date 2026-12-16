import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/host.dart';
import 'package:marshal_app/src/model/factory_priority.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/overview_model.dart';
import 'package:marshal_app/src/model/queue_model.dart';
import 'package:marshal_app/src/ui/floor/floor_list.dart';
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
}) {
  final entry = <String, Object?>{
    'itemId': item.id,
    'rank': rank,
    'lane': lane,
    'waiting': waiting,
    'on': on,
    if (priority != null) 'priority': priority,
    if (effectivePriority != null) 'effectivePriority': effectivePriority,
    if (inheritedFrom != null) 'inheritedFrom': inheritedFrom,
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
  );

  Widget screen(
    FloorModel model, {
    VoidCallback? onRetryQueue,
    void Function(String, {String? before, String? after})? onMove,
    void Function(String itemID, FactoryPriority priority)? onSetPriority,
    String? moveFailure,
  }) => FloorScreen(
    model: model,
    now: now,
    showQueue: true,
    onSelectOrder: (_, _) {},
    onRetryQueue: onRetryQueue,
    onMoveQueueRow: onMove,
    onSetQueuePriority: onSetPriority,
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
      FloorScreen(model: model, now: now),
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

    await pumpKit(tester, screen(model), width: 1440, height: 900);

    final canvas = tester.widget<DagCanvas>(find.byType(DagCanvas));
    expect(canvas.nodes.map((node) => node.id), [
      needed.id,
      dependent.id,
      apart.id,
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
    // The rack is closed, so only the attention list and the last queue rows
    // name the orders; the lane the rack would add is not drawn.
    expect(find.text('Running order'), findsOneWidget);
    expect(find.text('Order wo-2'), findsNWidgets(2));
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

    expect(find.text('URGENT'), findsNothing);
    expect(find.text('HIGH'), findsNothing);
    expect(find.text('NORMAL'), findsNothing);
    expect(find.text('LOW'), findsNothing);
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

    expect(find.text('URGENT'), findsOneWidget);
    expect(find.text('HIGH'), findsNothing);
    expect(find.text('NORMAL'), findsOneWidget);
    expect(find.text('LOW'), findsOneWidget);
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
}
