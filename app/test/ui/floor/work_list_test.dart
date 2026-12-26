import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/host.dart';
import 'package:marshal_app/src/model/floor_list_model.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/overview_model.dart';
import 'package:marshal_app/src/ui/factory/item_asks.dart';
import 'package:marshal_app/src/ui/floor/floor_list.dart';
import 'package:marshal_app/src/ui/floor/floor_screen.dart';
import 'package:marshal_app/src/ui/floor/work_desk.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/floor_list.dart';
import '../../support/kit.dart';

/// Work (Studio redesign D14): the Floor's list drawn as `WorkRow`s, the
/// detail pane Now draws beside it, and the actions both go through the one set
/// of ask rules. Everything here is built through `WorkDesk`, as the shell
/// builds it.
/// Pumps a frame, then past the menu's and the pane's short motion. A screen
/// with a running dot never goes quiet, so this does not wait for it to.
Future<void> settle(WidgetTester tester) async {
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 400));
}

void main() {
  final now = DateTime.utc(2026, 12, 12, 9, 35);

  FactoryItem stopped() => factoryItem(
    id: 'wo-rebase',
    title: 'Restack after the rebase',
    state: 'needs_input',
    project: '/home/u/marshal',
    decision: FactoryDecision.fromJson({
      'id': 'dec-rebase',
      'kind': 'restack_conflict',
      'question': '',
      'reason': 'main moved 3 commits since the plan was approved',
      'effectId': 'effect-1',
      'createdAt': '2026-12-12T04:35:00Z',
    }),
  );

  Map<(String, String), FactoryItemStatus> statuses() => {
    ('strix', 'wo-rebase'): FactoryItemStatus(
      itemID: 'wo-rebase',
      cause: 'restack_conflict',
      waitingOn: 'person',
      waitingSince: '2026-12-12T04:35:00Z',
      retryNeedsRounds: false,
      unpushed: 0,
      unpushedKnown: false,
      observedAt: '',
    ),
    ('strix', 'wo-work'): factoryStatusOf(
      'wo-work',
      waitingOn: 'worker',
      since: DateTime.utc(2026, 12, 12, 9, 20),
    ),
    ('strix', 'wo-queued'): factoryStatusOf(
      'wo-queued',
      waitingOn: 'need',
      since: DateTime.utc(2026, 12, 12, 8),
    ),
  };

  FloorModel floor({int lanes = 0}) => buildFloorModel(
    items: [
      (host: 'strix', item: stopped()),
      (
        host: 'strix',
        item: factoryItem(
          id: 'wo-work',
          title: 'Checks station on the assembly line',
          state: 'implementing',
          project: '/home/u/marshal',
        ),
      ),
      (
        host: 'strix',
        item: factoryItem(
          id: 'wo-queued',
          title: 'Inbox filters keep their order',
          state: 'queued',
          project: '/home/u/marshal',
          needs: const ['wo-work'],
        ),
      ),
    ],
    independentAgents: const [],
    hosts: [
      HostCapacity(
        host: 'strix',
        reach: HostReach.live,
        lastContact: now,
        threads: 3,
        needsYou: 1,
      ),
    ],
    needsYouCount: 1,
    readyPullCount: 0,
    lanes: lanes,
    queueHost: 'strix',
    statuses: statuses(),
    now: now,
  );

  /// Work as the shell builds it. [retried] counts a retry that reached the
  /// store; [refuse] makes the store refuse it, as the bridge does.
  Widget work(
    FloorModel model, {
    String? selectedId,
    List<String>? retried,
    bool refuse = false,
    List<(String, String)>? selected,
    List<String>? closed,
    Map<String, bool>? foldOverrides,
    FloorGrouping grouping = FloorGrouping.waitingOn,
    List<(String, String)>? openedPage,
  }) => WorkDesk(
    orders: model.allOrders,
    statuses: statuses(),
    asks: const [],
    now: now,
    itemAsksFor: (view, {required command, error}) => ItemAsks(
      item: view,
      now: now,
      conflict: error,
      onRetryWork: (choice) => command(() async {
        retried?.add(view.id);
        if (refuse) throw Exception('the bridge refused the retry');
        return null;
      }),
      onReconcile: ({bool stopped = false}) async {},
    ),
    onSelect: (host, id) => selected?.add((host, id)),
    onOpenFullPage: (host, id) => openedPage?.add((host, id)),
    builder: (context, tools) => FloorScreen(
      model: model,
      now: now,
      groups: floorListGroups(model.allOrders, statuses(), grouping, now),
      grouping: grouping,
      foldOverrides: foldOverrides,
      linkedItem: selectedId == null ? null : (host: 'strix', id: selectedId),
      rowActions: tools.rowActions,
      onSelectOrder: (host, id) => selected?.add((host, id)),
      onCloseOrder: () => closed?.add('closed'),
      onGrouping: (_) {},
      onAttachTui: (_) {},
    ),
  );

  final unfolded = {floorQueuedGroupKey: false, floorMergedGroupKey: false};

  testWidgets('each row is a WorkRow', (tester) async {
    await pumpKit(
      tester,
      work(floor(), foldOverrides: unfolded),
      width: 1440,
      height: 900,
    );
    expect(find.byType(WorkRow), findsNWidgets(3));
    expect(find.text('Restack after the rebase'), findsOneWidget);
  });

  testWidgets('queued rows say what they wait for', (tester) async {
    await pumpKit(
      tester,
      work(floor(), foldOverrides: unfolded),
      width: 1440,
      height: 900,
    );
    final queued = find.ancestor(
      of: find.text('Inbox filters keep their order'),
      matching: find.byType(WorkRow),
    );
    expect(queued, findsOneWidget);
    expect(
      find.descendant(
        of: queued,
        matching: find.textContaining(
          'Waits for “Checks station on the assembly line”',
        ),
      ),
      findsOneWidget,
    );
  });

  testWidgets('no group is boxed', (tester) async {
    await pumpKit(
      tester,
      work(floor(), foldOverrides: unfolded),
      width: 1440,
      height: 900,
    );
    // A group is a coloured word and its rows: the list draws no `Surface` (the
    // kit's bordered box) of its own.
    expect(
      find.descendant(
        of: find.byType(FloorList),
        matching: find.byType(Surface),
      ),
      findsNothing,
    );
    expect(find.text('Needs you'), findsOneWidget);
  });

  testWidgets('the grouping is three tabs, and one press regroups', (
    tester,
  ) async {
    final chosen = <FloorGrouping>[];
    final model = floor();
    await pumpKit(
      tester,
      WorkDesk(
        orders: model.allOrders,
        statuses: statuses(),
        asks: const [],
        now: now,
        builder: (context, tools) => FloorScreen(
          model: model,
          now: now,
          groups: floorListGroups(
            model.allOrders,
            statuses(),
            FloorGrouping.waitingOn,
            now,
          ),
          onGrouping: chosen.add,
          rowActions: tools.rowActions,
          onAttachTui: (_) {},
        ),
      ),
      width: 1440,
      height: 900,
    );
    expect(find.text('Group by'), findsNothing);
    expect(find.textContaining('\u25BE'), findsNothing);
    expect(find.text('Waiting on'), findsOneWidget);
    expect(find.text('Programme'), findsOneWidget);
    expect(find.text('Stage'), findsOneWidget);
    await tester.tap(find.text('Programme'));
    await settle(tester);
    expect(chosen, [FloorGrouping.programme]);
  });

  /// Work with the item's page built, as the shell builds it.
  Widget paged(
    FloorModel model, {
    String? selectedId,
    List<(String, String)>? selected,
  }) => FloorScreen(
    model: model,
    now: now,
    groups: floorListGroups(
      model.allOrders,
      statuses(),
      FloorGrouping.waitingOn,
      now,
    ),
    foldOverrides: unfolded,
    linkedItem: selectedId == null ? null : (host: 'strix', id: selectedId),
    itemPageFor: (host, id) => Text('page of $id'),
    onSelectOrder: (host, id) => selected?.add((host, id)),
    onGrouping: (_) {},
    onAttachTui: (_) {},
  );

  testWidgets('selecting a row opens its page beside the list at 1440', (
    tester,
  ) async {
    final selected = <(String, String)>[];
    await pumpKit(
      tester,
      paged(floor(), selected: selected),
      width: 1440,
      height: 900,
    );
    await tester.tap(find.text('Checks station on the assembly line'));
    await settle(tester);
    expect(selected, [('strix', 'wo-work')]);
    expect(find.text('page of wo-work'), findsOneWidget);
    // The list stays beside it.
    expect(find.byType(WorkRow), findsNWidgets(3));
  });

  testWidgets('at 390 the page takes the list\'s place', (tester) async {
    await pumpKit(
      tester,
      paged(floor(), selectedId: 'wo-rebase'),
      width: 390,
      height: 900,
    );
    expect(find.text('page of wo-rebase'), findsOneWidget);
    expect(find.byType(WorkRow), findsNothing);
  });

  testWidgets('a row action goes through the item asks', (tester) async {
    final retried = <String>[];
    await pumpKit(
      tester,
      work(floor(), retried: retried),
      width: 1440,
      height: 900,
    );
    expect(find.text('Retry'), findsOneWidget);
    await tester.tap(find.text('Retry'));
    await settle(tester);
    expect(retried, ['wo-rebase']);
  });

  testWidgets('the rack starts expanded on work', (tester) async {
    await pumpKit(tester, work(floor(lanes: 2)), width: 1440, height: 900);
    expect(tester.widget<WorkerRack>(find.byType(WorkerRack)).open, isTrue);
  });

  testWidgets('the title reads Work', (tester) async {
    await pumpKit(tester, work(floor()), width: 1440, height: 900);
    expect(find.text('Work'), findsWidgets);
    expect(find.text('Factory floor'), findsNothing);
  });

  testWidgets('the health bar has no Timeline button and hides empty facts', (
    tester,
  ) async {
    await pumpKit(
      tester,
      const FloorHealthBar(
        health: FloorHealthLine(
          scheduler: 'unknown',
          lostNow: 0,
          lanesBusy: 0,
          lanes: 0,
          lostRecent: Duration.zero,
        ),
      ),
    );
    expect(find.text('Timeline \u2192'), findsNothing);
    expect(find.byType(Btn), findsNothing);
    expect(find.text('Unknown'), findsNothing);
    expect(find.textContaining('Lost now'), findsNothing);

    await pumpKit(
      tester,
      const FloorHealthBar(
        health: FloorHealthLine(
          scheduler: 'running',
          lostNow: 2,
          lanesBusy: 1,
          lanes: 3,
          lostRecent: Duration.zero,
        ),
      ),
    );
    expect(find.text('Running'), findsOneWidget);
    expect(find.text('Lost now 2'), findsOneWidget);
  });
}
