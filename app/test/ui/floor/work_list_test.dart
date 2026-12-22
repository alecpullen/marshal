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
import 'package:marshal_app/src/ui/now/now_detail.dart';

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
    // Paused: the bridge clears the decision and admits resume and close alone.
    ('strix', 'wo-paused'): FactoryItemStatus(
      itemID: 'wo-paused',
      waitingOn: 'person',
      waitingSince: '2026-12-12T07:00:00Z',
      retryNeedsRounds: false,
      unpushed: 0,
      unpushedKnown: false,
      observedAt: '',
      actions: const ['resume', 'close'],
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

  FloorModel floor({int lanes = 0, bool paused = false}) => buildFloorModel(
    items: [
      if (paused)
        (
          host: 'strix',
          item: factoryItem(
            id: 'wo-paused',
            title: 'Paused for the release',
            state: 'stopped',
            project: '/home/u/marshal',
          ),
        ),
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
    List<String>? resumed,
    List<String>? closedWith,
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
      onResume: () => command(() async {
        resumed?.add(view.id);
        if (refuse) throw Exception('the bridge refused the resume');
        return null;
      }),
      onClose: (reason, closePR) => command(() async {
        closedWith?.add('$reason/$closePR');
        if (refuse) throw Exception('the bridge refused the close');
        return null;
      }),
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
      detailBuilder: tools.detail,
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
        matching: find.textContaining('Waits for checks station'),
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
    expect(find.text('Waiting on you'), findsOneWidget);
  });

  testWidgets('the grouping is one dropdown, and choosing programme regroups', (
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
          detailBuilder: tools.detail,
          onAttachTui: (_) {},
        ),
      ),
      width: 1440,
      height: 900,
    );
    expect(find.text('Group by'), findsNothing);
    await tester.tap(find.text('Waiting on \u25BE'));
    await settle(tester);
    expect(find.text('Programme'), findsOneWidget);
    expect(find.text('Stage'), findsOneWidget);
    await tester.tap(find.text('Programme'));
    await settle(tester);
    expect(chosen, [FloorGrouping.programme]);
  });

  testWidgets('selecting a row opens the detail pane at 1440', (tester) async {
    final selected = <(String, String)>[];
    await pumpKit(
      tester,
      work(floor(), selected: selected, foldOverrides: unfolded),
      width: 1440,
      height: 900,
    );
    expect(find.byType(NowDetail), findsNothing);
    await tester.tap(find.text('Checks station on the assembly line'));
    await settle(tester);
    expect(selected, [('strix', 'wo-work')]);
    expect(find.byType(NowDetail), findsOneWidget);
    expect(find.text('Open full page \u2197'), findsOneWidget);
    // The list stays beside it.
    expect(find.byType(WorkRow), findsNWidgets(3));
  });

  testWidgets('Open full page opens the item page', (tester) async {
    final page = <(String, String)>[];
    await pumpKit(
      tester,
      work(floor(), selectedId: 'wo-work', openedPage: page),
      width: 1440,
      height: 900,
    );
    await tester.tap(find.text('Open full page \u2197'));
    await tester.pump();
    expect(page, [('strix', 'wo-work')]);
  });

  testWidgets('at 390 the pane covers the list, opaque, with its own close', (
    tester,
  ) async {
    final closed = <String>[];
    await pumpKit(
      tester,
      work(floor(), selectedId: 'wo-rebase', closed: closed),
      width: 390,
      height: 900,
    );
    final pane = find.byType(NowDetail);
    expect(pane, findsOneWidget);
    expect(tester.getSize(find.byType(DetailPane)).width, 390 - 32);
    // It is the pane the kit draws, whose fill is the card's: at the left edge
    // of the screen's width, nothing of the list shows beside it.
    expect(tester.getTopLeft(find.byType(DetailPane)).dx, 16);
    await tester.tap(find.byTooltip('Close'));
    await tester.pump();
    expect(closed, ['closed']);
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

  testWidgets('a refused action stays, with the refusal beside the card', (
    tester,
  ) async {
    final retried = <String>[];
    await pumpKit(
      tester,
      work(floor(), selectedId: 'wo-rebase', retried: retried, refuse: true),
      width: 1440,
      height: 900,
    );
    await tester.tap(find.text('Retry').first);
    await settle(tester);
    expect(retried, ['wo-rebase']);
    // The press did not hide or advance anything: the item and its action are
    // still there for the person to decide again.
    expect(find.text('Restack after the rebase'), findsWidgets);
    expect(find.text('Retry'), findsWidgets);
    expect(find.textContaining('refused the retry'), findsWidgets);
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

  group('a paused item on Work', () {
    testWidgets('its row offers Resume, which resumes through the item asks', (
      tester,
    ) async {
      final resumed = <String>[];
      await pumpKit(
        tester,
        work(floor(paused: true), resumed: resumed),
        width: 1440,
        height: 900,
      );
      expect(find.text('Paused for the release'), findsOneWidget);
      await tester.tap(find.widgetWithText(Btn, 'Resume'));
      await settle(tester);
      expect(resumed, ['wo-paused']);
    });

    testWidgets('a refused Resume stays on the row and is said', (
      tester,
    ) async {
      final resumed = <String>[];
      await pumpKit(
        tester,
        work(
          floor(paused: true),
          selectedId: 'wo-paused',
          resumed: resumed,
          refuse: true,
        ),
        width: 1440,
        height: 900,
      );
      await tester.tap(find.widgetWithText(Btn, 'Resume').first);
      await settle(tester);
      expect(resumed, ['wo-paused']);
      expect(find.widgetWithText(Btn, 'Resume'), findsWidgets);
      expect(find.textContaining('refused the resume'), findsWidgets);
    });

    testWidgets('Close in the pane asks for a reason, then sends it', (
      tester,
    ) async {
      final closedWith = <String>[];
      await pumpKit(
        tester,
        work(
          floor(paused: true),
          selectedId: 'wo-paused',
          closedWith: closedWith,
        ),
        width: 1440,
        height: 900,
      );
      expect(find.byType(NowDetail), findsOneWidget);
      await tester.tap(
        find
            .descendant(
              of: find.byType(NowDetail),
              matching: find.widgetWithText(Btn, 'Close'),
            )
            .first,
      );
      await settle(tester);
      await tester.enterText(find.byType(EditableText).last, 'Superseded');
      await tester.pump();
      await tester.tap(find.widgetWithText(Btn, 'Close').last);
      await settle(tester);
      expect(closedWith, ['Superseded/false']);
    });

    testWidgets('a refused Close keeps the form, the reason and the words', (
      tester,
    ) async {
      final closedWith = <String>[];
      await pumpKit(
        tester,
        work(
          floor(paused: true),
          selectedId: 'wo-paused',
          closedWith: closedWith,
          refuse: true,
        ),
        width: 1440,
        height: 900,
      );
      await tester.tap(
        find
            .descendant(
              of: find.byType(NowDetail),
              matching: find.widgetWithText(Btn, 'Close'),
            )
            .first,
      );
      await settle(tester);
      await tester.enterText(find.byType(EditableText).last, 'Superseded');
      await tester.pump();
      await tester.tap(find.widgetWithText(Btn, 'Close').last);
      await settle(tester);
      expect(closedWith, ['Superseded/false']);
      expect(find.textContaining('refused the close'), findsWidgets);
      expect(
        tester
            .widget<EditableText>(find.byType(EditableText).last)
            .controller
            .text,
        'Superseded',
      );
    });
  });
}
