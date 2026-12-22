import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/host.dart';
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/floor_list_model.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/overview_model.dart';
import 'package:marshal_app/src/model/thread_ref.dart';
import 'package:marshal_app/src/ui/floor/floor_item_view.dart';
import 'package:marshal_app/src/ui/floor/floor_list.dart';
import 'package:marshal_app/src/ui/floor/floor_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/floor_list.dart';
import '../../support/kit.dart';

void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  FloorModel sampleFloor({
    List<HealthRow> health = const [],
    String? selectedItemId = 'wo-impl',
  }) {
    final planItem = factoryItem(
      id: 'wo-plan',
      title: 'Draft intake workflow',
      state: 'draft',
      project: '/home/u/marshal',
      workers: [
        factoryWorker(agentId: 'ag-plan', sessionId: 's-plan', role: 'planner'),
      ],
    );
    final implItem = factoryItem(
      id: 'wo-impl',
      title: 'Stacked PR DAG & conduits',
      state: 'implementing',
      project: '/home/u/marshal',
      workers: [
        factoryWorker(
          agentId: 'ag-impl',
          sessionId: 's-impl',
          role: 'implementer',
        ),
      ],
      prs: [
        factoryPR(number: 101, headSHA: 'sha10100', baseRef: 'main'),
        FactoryPR.fromJson({
          'number': 102,
          'url': 'https://forge.test/o/r/pull/102',
          'nodeId': 'node-102',
          'headRef': 'factory/wo-impl-2',
          'baseRef': 'factory/item-1',
          'headSha': 'sha10200',
          'baseSha': 'sha10100',
          'state': 'open',
          'draft': true,
        }),
      ],
    );
    final reviewItem = factoryItem(
      id: 'wo-rev',
      title: 'Verify telemetry host chips',
      state: 'reviewing',
      project: '/home/u/widgets',
      workers: [
        factoryWorker(agentId: 'ag-rev', sessionId: 's-rev', role: 'reviewer'),
      ],
    );
    final readyItem = factoryItem(
      id: 'wo-ship',
      title: 'Ship worker rack slots',
      state: 'ready',
      project: '/home/u/widgets',
    );

    return buildFloorModel(
      items: [
        (host: 'studio-box', item: planItem),
        (host: 'studio-box', item: implItem),
        (host: 'mac-mini', item: reviewItem),
        (host: 'local', item: readyItem),
      ],
      independentAgents: const [],
      hosts: [
        HostCapacity(
          host: 'studio-box',
          reach: HostReach.live,
          lastContact: now,
          threads: 2,
          needsYou: 0,
        ),
        HostCapacity(
          host: 'mac-mini',
          reach: HostReach.live,
          lastContact: now,
          threads: 1,
          needsYou: 0,
        ),
      ],
      needsYouCount: 0,
      readyPullCount: 1,
      spend: const SpendSummary(
        day: '2026-11-17',
        spentUSD: 4.2,
        capUSD: 10,
        blocked: false,
      ),
      selectedItemId: selectedItemId,
      health: health,
    );
  }

  testWidgets('an authoritative empty list does not restore fallback rows', (
    tester,
  ) async {
    await pumpKit(
      tester,
      FloorScreen(
        model: sampleFloor(),
        now: now,
        groups: const [],
        foldOverrides: const {'rack': true},
      ),
      width: 1440,
      height: 1000,
    );

    expect(find.text('Agents working'), findsNothing);
    expect(find.text('Stacked PR DAG & conduits'), findsNothing);
  });

  testWidgets('the queue tab only counts a queue that has answered', (
    tester,
  ) async {
    Widget floor(StateKind state) => FloorScreen(
      model: sampleFloor(),
      now: now,
      queueState: state,
      showQueue: true,
    );
    for (final state in [StateKind.loading, StateKind.error, StateKind.empty]) {
      await pumpKit(tester, floor(state), width: 1440, height: 1000);
      final tabs = tester.widget<Tabs>(
        find.byWidgetPredicate(
          (widget) => widget is Tabs && widget.tabs.first.label == 'Waiting',
        ),
      );
      expect(tabs.tabs.first.count, state == StateKind.empty ? 0 : null);
    }
  });

  testWidgets('live row insertion preserves the visible row and its offset', (
    tester,
  ) async {
    final items = List.generate(
      22,
      (i) => factoryItem(
        id: 'work-${i.toString().padLeft(2, '0')}',
        title: 'Active item ${i.toString().padLeft(2, '0')}',
        state: 'implementing',
      ),
    );
    final incoming = ValueNotifier<List<FactoryItem>>(items);
    addTearDown(incoming.dispose);
    await pumpKit(
      tester,
      ValueListenableBuilder<List<FactoryItem>>(
        valueListenable: incoming,
        builder: (context, entries, _) {
          final model = buildFloorModel(
            items: [for (final item in entries) (host: 'strix', item: item)],
            independentAgents: const [],
            hosts: const [],
            needsYouCount: 0,
            readyPullCount: 0,
          );
          return FloorScreen(
            model: model,
            now: now,
            groups: floorListGroups(
              model.allOrders,
              const {},
              FloorGrouping.waitingOn,
              now,
            ),
          );
        },
      ),
      width: 1440,
      height: 600,
    );

    final reference = find.text('Active item 10');
    await tester.ensureVisible(reference);
    await tester.pump();
    final before = tester.getTopLeft(reference).dy;
    incoming.value = [
      factoryItem(id: 'new-priority', title: 'New pause', state: 'needs_input'),
      ...items,
    ];
    await tester.pump();
    await tester.pump();

    expect(tester.getTopLeft(reference).dy, closeTo(before, 1));
  });

  testWidgets('renders the attention list, worker rack and the three views', (
    tester,
  ) async {
    final floor = sampleFloor();
    await pumpKit(
      tester,
      FloorScreen(
        model: floor,
        now: now,
        // Every group open: this test is about what a row draws, and Queued
        // folds by default (D10).
        foldOverrides: const {'queued': false, 'merged': false, 'rack': true},
        onNewWorkOrder: () {},
        onSelectProject: (_) {},
        onAttachTui: (_) {},
      ),
      width: 1440,
      height: 900,
    );

    expect(find.text('Work'), findsWidgets);
    // The Floor opens on the attention list (floor-attention D1): the three
    // views, the grouping control and a row per item.
    expect(find.text('List'), findsOneWidget);
    expect(find.text('Timeline'), findsOneWidget);
    expect(find.text('Queue'), findsOneWidget);
    expect(find.byType(FloorList), findsOneWidget);
    // The grouping is one dropdown in the list's header, not three chips.
    expect(find.text('Group by'), findsNothing);
    expect(find.text('Waiting on \u25BE'), findsOneWidget);
    expect(find.text('Programme \u25BE'), findsNothing);
    for (final title in const [
      'Draft intake workflow',
      'Stacked PR DAG & conduits',
      'Verify telemetry host chips',
      'Ship worker rack slots',
    ]) {
      expect(
        find.descendant(of: find.byType(FloorList), matching: find.text(title)),
        findsOneWidget,
        reason: title,
      );
    }

    // The order graph is gone from the floor (factory-floor.md §7), and the
    // rack keeps its place under the list.
    expect(find.byType(DagCanvas), findsNothing);
    expect(find.byType(WorkerRack), findsOneWidget);
  });

  testWidgets('the header shows the attention line', (tester) async {
    final floor = sampleFloor();
    await pumpKit(
      tester,
      FloorScreen(model: floor, now: now, onSelectProject: (_) {}),
      width: 1440,
      height: 900,
    );

    // The wide bar's subtitle counts what needs attention (legibility D10),
    // not how many orders exist: one draft needs the person, and the two
    // items in implement and review are running.
    expect(find.text('1 need you · 2 running'), findsOneWidget);
    expect(
      tester.widget<TopBar>(find.byType(TopBar)).subtitle,
      attentionLine(floor.allOrders),
    );
  });

  testWidgets(
    'an order waiting on CI sits in the Checks station with its progress',
    (tester) async {
      FactoryItem ciItem(String id, List<FactoryCheck> checks) => factoryItem(
        id: id,
        title: 'Order $id',
        state: 'checking',
        project: '/home/u/widgets',
        rounds: [factoryRound(number: 1, ci: factoryCI(checks: checks))],
      );
      final model = buildFloorModel(
        items: [
          (
            host: 'local',
            item: ciItem('wo-ok', [
              factoryCheck(name: 'a'),
              factoryCheck(name: 'b', status: 'in_progress', conclusion: ''),
            ]),
          ),
          (
            host: 'local',
            item: ciItem('wo-bad', [
              factoryCheck(name: 'a'),
              factoryCheck(name: 'b', conclusion: 'failure'),
            ]),
          ),
          (
            host: 'local',
            item: factoryItem(
              id: 'wo-new',
              title: 'Order wo-new',
              state: 'checking',
              project: '/home/u/widgets',
            ),
          ),
          (
            host: 'local',
            item: factoryItem(
              id: 'wo-rev',
              title: 'Order wo-rev',
              state: 'reviewing',
              project: '/home/u/widgets',
            ),
          ),
        ],
        independentAgents: const [],
        hosts: [
          HostCapacity(
            host: 'local',
            reach: HostReach.live,
            lastContact: now,
            threads: 4,
            needsYou: 0,
          ),
        ],
        needsYouCount: 0,
        readyPullCount: 0,
      );

      await pumpKit(
        tester,
        FloorScreen(
          model: model,
          now: now,
          foldOverrides: const {'rack': true},
          onNewWorkOrder: () {},
        ),
        width: 1440,
        height: 900,
      );

      // Who has each item's next move: the three checking items wait on CI and
      // the reviewing one on its worker (floor-attention D2, D3).
      final statuses = {
        ('local', 'wo-ok'): factoryStatusOf('wo-ok', waitingOn: 'checks'),
        ('local', 'wo-bad'): factoryStatusOf('wo-bad', waitingOn: 'checks'),
        ('local', 'wo-new'): factoryStatusOf('wo-new', waitingOn: 'checks'),
        ('local', 'wo-rev'): factoryStatusOf('wo-rev', waitingOn: 'worker'),
      };
      await pumpKit(
        tester,
        FloorScreen(
          model: model,
          now: now,
          groups: floorGroupsOf(model, now, statuses: statuses),
          foldOverrides: const {'rack': true},
          onNewWorkOrder: () {},
        ),
        width: 1440,
        height: 900,
      );

      // Grouped by who has the next move, the three that wait on CI sit in one
      // group and say what the checks are doing; the reviewer is working.
      expect(find.text('Waiting on checks'), findsOneWidget);
      expect(find.text('Agents working'), findsOneWidget);
      expect(find.text('1 of 2 checks passed'), findsOneWidget);
      expect(find.text('Waiting for checks to start'), findsOneWidget);
      expect(find.text('Reviewing'), findsOneWidget);

      // The stage is a fact about the item, so every row still shows it.
      expect(find.byType(StageMarker), findsWidgets);
    },
  );

  testWidgets(
    'tapping an attention row fires onSelectOrder and rack slot fires '
    'onAttachTui',
    (tester) async {
      final floor = sampleFloor();
      (String, String)? selectedOrder;
      String? attachedCommand;

      await pumpKit(
        tester,
        FloorScreen(
          model: floor,
          now: now,
          foldOverrides: const {'rack': false, 'rack:parked': false},
          onSelectOrder: (host, id) => selectedOrder = (host, id),
          onAttachTui: (cmd) => attachedCommand = cmd,
        ),
        width: 1440,
        height: 900,
      );

      await tester.tap(
        find.descendant(
          of: find.byType(FloorList),
          matching: find.text('Verify telemetry host chips'),
        ),
      );
      await tester.pump();
      expect(selectedOrder, ('mac-mini', 'wo-rev'));

      await tester.tap(
        find.descendant(
          of: find.byType(WorkerRack),
          matching: find.text('Implementer'),
        ),
      );
      await tester.pump();
      expect(attachedCommand, 'marshal attach ag-impl --host studio-box');
    },
  );

  testWidgets(
    'tapping an attention row at 800px selects it and opens the item as a '
    'modal',
    (tester) async {
      final floor = sampleFloor();
      (String, String)? selected;

      await pumpKit(
        tester,
        FloorScreen(
          model: floor,
          now: now,
          onSelectOrder: (host, id) => selected = (host, id),
          onAttachTui: (_) {},
          itemBuilder: floorItemBuilder(now: now),
        ),
        width: 800,
        height: 900,
      );

      await tester.tap(
        find.descendant(
          of: find.byType(FloorList),
          matching: find.text('Draft intake workflow'),
        ),
      );
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 400));

      expect(selected, ('studio-box', 'wo-plan'));
      expect(find.byType(Sheet), findsOneWidget);
      expect(find.byType(FloorItemView), findsOneWidget);
    },
  );

  testWidgets('pin to side keeps the item open while another row is opened', (
    tester,
  ) async {
    var model = sampleFloor();
    await pumpKit(
      tester,
      StatefulBuilder(
        builder: (context, setState) => FloorScreen(
          model: model,
          now: now,
          pinned: true,
          onPinned: (_) {},
          onSelectOrder: (host, id) =>
              setState(() => model = sampleFloor(selectedItemId: id)),
          onAttachTui: (_) {},
          itemBuilder: floorItemBuilder(now: now),
        ),
      ),
      width: 1440,
      height: 900,
    );

    // The selected item is the panel's, and the list is still drawn beside it
    // (D6: the list stays usable while the item is open).
    expect(
      find.descendant(
        of: find.byType(FloorItemView),
        matching: find.text('Stacked PR DAG & conduits'),
      ),
      findsOneWidget,
    );
    expect(find.byType(FloorList), findsOneWidget);

    await tester.tap(
      find.descendant(
        of: find.byType(FloorList),
        matching: find.text('Verify telemetry host chips'),
      ),
    );
    await tester.pump();

    // Opening another row swaps the panel to it and keeps the item open: no
    // sheet, no closed panel.
    expect(find.byType(Sheet), findsNothing);
    expect(
      find.descendant(
        of: find.byType(FloorItemView),
        matching: find.text('Verify telemetry host chips'),
      ),
      findsOneWidget,
    );
    expect(
      find.descendant(
        of: find.byType(FloorItemView),
        matching: find.text('Stacked PR DAG & conduits'),
      ),
      findsNothing,
    );
  });

  testWidgets('a pinned item stays beside the Timeline view', (tester) async {
    final model = sampleFloor();
    await pumpKit(
      tester,
      FloorScreen(
        model: model,
        now: now,
        pinned: true,
        onPinned: (_) {},
        onSelectOrder: (_, _) {},
        onAttachTui: (_) {},
        itemBuilder: floorItemBuilder(now: now),
      ),
      width: 1440,
      height: 900,
    );

    expect(find.byType(FloorItemView), findsOneWidget);

    // D6 states it plainly: switching to the Timeline keeps the panel, and D8
    // has a timeline row swap it. This Floor was given no rows, which is also
    // the empty case that used to draw a bare axis with no words.
    await tester.tap(find.text('Timeline'));
    await tester.pump();

    expect(find.text('Nothing to trace yet.'), findsOneWidget);
    expect(find.byType(FloorItemView), findsOneWidget);
    expect(find.byType(Sheet), findsNothing);
  });

  testWidgets('pop out returns the item to a modal', (tester) async {
    var pinned = true;
    final model = sampleFloor();
    await pumpKit(
      tester,
      StatefulBuilder(
        builder: (context, setState) => FloorScreen(
          model: model,
          now: now,
          pinned: pinned,
          onPinned: (next) => setState(() => pinned = next),
          onAttachTui: (_) {},
          itemBuilder: floorItemBuilder(now: now),
        ),
      ),
      width: 1440,
      height: 900,
    );

    expect(find.byType(Sheet), findsNothing);
    await tester.tap(find.byTooltip(popOutLabel));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 400));

    // The item does not vanish when its panel closes: it is a modal again, on
    // the item the selection kept (D6). The sheet draws the title, so that is
    // where the item is named.
    expect(find.byType(Sheet), findsOneWidget);
    expect(
      find.descendant(
        of: find.byType(Sheet),
        matching: find.text('Stacked PR DAG & conduits'),
      ),
      findsOneWidget,
    );
    expect(find.byType(FloorItemView), findsOneWidget);
  });

  testWidgets(
    'on a phone the item opens as a full-height sheet with the ask first',
    (tester) async {
      final question = FactoryDecision.fromJson({
        'id': 'dec-phone',
        'kind': 'question',
        'question': 'Should the capture branch keep the old shim?',
        'reason': 'the plan names both',
        'effectId': 'effect-phone',
        'createdAt': '2026-11-17T03:35:00Z',
      });
      final floor = buildFloorModel(
        items: [
          (
            host: 'studio-box',
            item: factoryItem(
              id: 'wo-ask',
              title: 'Restack the capture branch',
              state: 'needs_input',
              project: '/home/u/marshal',
              decision: question,
            ),
          ),
        ],
        independentAgents: const [],
        hosts: [
          HostCapacity(
            host: 'studio-box',
            reach: HostReach.live,
            lastContact: now,
            threads: 1,
            needsYou: 1,
          ),
        ],
        needsYouCount: 1,
        readyPullCount: 0,
        now: now,
      );

      await pumpKit(
        tester,
        FloorScreen(
          model: floor,
          now: now,
          onSelectOrder: (_, _) {},
          onAttachTui: (_) {},
          itemBuilder: floorItemBuilder(now: now),
        ),
        width: 390,
        height: 844,
      );

      final card = find.descendant(
        of: find.byType(FloorList),
        matching: find.text('Restack the capture branch'),
      );
      await tester.scrollUntilVisible(card, 200);
      await tester.tap(card);
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 400));

      expect(find.byType(Sheet), findsOneWidget);
      // The phone's sheet fills the height under the safe area (task 1, D10).
      final sheet = tester.getRect(find.byType(Sheet));
      expect(sheet.top, closeTo(Space.s32, 2));
      expect(sheet.bottom, closeTo(844, 2));
      // The ask is the first thing in it: the reason the person opened the item
      // is on the first screen (D10).
      expect(
        tester.getTopLeft(find.byType(AskCard)).dy,
        lessThan(tester.getTopLeft(find.byType(StageStrip)).dy),
      );
      // Below Layout.medium there is no side to pin to (D6).
      expect(find.byType(FloorPinButton), findsNothing);
    },
  );

  testWidgets('tapping an order card at 1440px selects it without a Sheet', (
    tester,
  ) async {
    final floor = sampleFloor();
    (String, String)? selected;

    await pumpKit(
      tester,
      FloorScreen(
        model: floor,
        now: now,
        onSelectOrder: (host, id) => selected = (host, id),
        onAttachTui: (_) {},
      ),
      width: 1440,
      height: 900,
    );

    await tester.tap(
      find.descendant(
        of: find.byType(FloorList),
        matching: find.text('Draft intake workflow'),
      ),
    );
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 400));

    expect(selected, ('studio-box', 'wo-plan'));
    expect(find.byType(Sheet), findsNothing);
  });

  testWidgets('the list is not capped at half the floor at 1440x900', (
    tester,
  ) async {
    final items = [
      for (var i = 1; i <= 6; i++)
        (
          host: 'studio-box',
          item: factoryItem(
            id: 'wo-plan-$i',
            title: 'Planned order $i',
            state: 'draft',
            project: '/home/u/marshal',
          ),
        ),
    ];
    final floor = buildFloorModel(
      items: items,
      independentAgents: const [],
      hosts: const [],
      needsYouCount: 0,
      readyPullCount: 0,
      lanes: 4,
    );

    await pumpKit(
      tester,
      FloorScreen(
        model: floor,
        now: now,
        onSelectOrder: (_, _) {},
        onAttachTui: (_) {},
      ),
      width: 1440,
      height: 900,
    );

    // The list's scroll area runs down to the rack: more than the half of the
    // floor the order graph used to leave it.
    final line = tester.getRect(
      find
          .ancestor(
            of: find.byType(FloorList),
            matching: find.byType(Scrollable),
          )
          .first,
    );
    final rack = tester.getRect(find.byType(WorkerRack));
    expect(line.height, greaterThan(900 / 2));
    expect(line.bottom, closeTo(rack.top, 1));
  });

  for (final kind in const [
    StateKind.loading,
    StateKind.empty,
    StateKind.stale,
    StateKind.error,
    StateKind.unavailable,
    StateKind.unauthorized,
  ]) {
    testWidgets('renders StateMessage for ${kind.name}', (tester) async {
      final floor = sampleFloor();
      await pumpKit(
        tester,
        FloorScreen(
          model: floor,
          now: now,
          state: kind,
          staleAge: '4m',
          onRetry: () {},
          onNewWorkOrder: () {},
        ),
        width: 1440,
        height: 900,
      );

      final messages = tester
          .widgetList<StateMessage>(find.byType(StateMessage))
          .map((m) => m.kind)
          .toList();
      expect(messages, contains(kind));
      if (kind == StateKind.empty) {
        expect(messages, [StateKind.empty]);
        // An empty floor draws one empty state: no list and no rows
        // (floor-attention D1).
        expect(find.byType(FloorList), findsNothing);
        expect(find.text('New work item'), findsOneWidget);
      }
    });
  }

  // A floor that could not be read is one error, in plain words. Its empty
  // model counts nothing, and "Nothing on the floor" beside the error claimed
  // the floor was read and found empty.
  for (final width in const [1440.0, 390.0]) {
    testWidgets('a floor that could not be read says only so at $width', (
      tester,
    ) async {
      var retries = 0;
      await pumpKit(
        tester,
        FloorScreen(
          model: buildFloorModel(
            items: const [],
            independentAgents: const [],
            hosts: const [],
            needsYouCount: 0,
            readyPullCount: 0,
          ),
          now: now,
          state: StateKind.error,
          stateDetail:
              'The Studio could not reach the daemon to load the factory.',
          onRetry: () => retries++,
          onNewWorkOrder: () {},
        ),
        width: width,
        height: 900,
      );

      expect(find.text('Nothing on the floor'), findsNothing);
      final messages = tester
          .widgetList<StateMessage>(find.byType(StateMessage))
          .map((m) => m.kind)
          .toList();
      expect(messages, [StateKind.error]);
      expect(
        find.text('The Studio could not reach the daemon to load the factory.'),
        findsOneWidget,
      );
      expect(find.textContaining('TypeError'), findsNothing);
      await tester.tap(find.text('Try again'));
      expect(retries, 1);
    });
  }

  testWidgets('a floor with orders keeps them under a stale mark', (
    tester,
  ) async {
    await pumpKit(
      tester,
      FloorScreen(
        model: sampleFloor(),
        now: now,
        state: StateKind.stale,
        staleAge: '4m',
        stateDetail:
            'The Studio could not reach the daemon to load the factory.',
        onRetry: () {},
        onNewWorkOrder: () {},
      ),
      width: 1440,
      height: 900,
    );

    // The orders are still the list's rows while the mark is stale: the rows
    // say what the last read held, and the mark says it may have moved on.
    expect(find.byType(FloorList), findsOneWidget);
    expect(find.text('Stacked PR DAG & conduits'), findsWidgets);
    final messages = tester
        .widgetList<StateMessage>(find.byType(StateMessage))
        .map((m) => m.kind)
        .toList();
    expect(messages, contains(StateKind.stale));
    expect(messages, isNot(contains(StateKind.error)));
  });

  FloorModel idleFloor({bool withRack = false}) => buildFloorModel(
    items: const [],
    independentAgents: withRack
        ? [
            threadFor(
              'studio-box',
              agent(
                id: 'ag-coord-1',
                name: 'Floor coordinator',
                project: '/home/u/marshal',
                status: AgentState.agentRunning,
                activity: 'Watching repo queue',
              ),
            ),
          ]
        : const [],
    hosts: [
      HostCapacity(
        host: 'studio-box',
        reach: HostReach.live,
        lastContact: now,
        threads: withRack ? 1 : 0,
        needsYou: 0,
      ),
    ],
    needsYouCount: 0,
    readyPullCount: 0,
  );

  testWidgets(
    'idle floor on desktop keeps one empty state, active rack, and one CTA',
    (tester) async {
      String? attached;
      var newWorkOrderTaps = 0;

      await pumpKit(
        tester,
        FloorScreen(
          model: idleFloor(withRack: true),
          now: now,
          foldOverrides: const {'rack': false, 'rack:parked': false},
          onNewWorkOrder: () => newWorkOrderTaps++,
          onAttachTui: (cmd) => attached = cmd,
        ),
        width: 1440,
        height: 900,
      );

      expect(find.byType(TopBar), findsOneWidget);
      // The bays and their "Nothing in this station" lines are gone: an idle
      // floor is one empty state above its rack (floor-attention D1).
      expect(find.byType(FloorList), findsNothing);

      final emptyState = tester.widget<StateMessage>(find.byType(StateMessage));
      expect(emptyState.kind, StateKind.empty);
      expect(find.text('New work item'), findsOneWidget);

      await tester.tap(find.text('New work item'));
      await tester.pump();
      expect(newWorkOrderTaps, 1);

      expect(find.byType(WorkerRack), findsOneWidget);
      await tester.tap(
        find.descendant(
          of: find.byType(WorkerRack),
          matching: find.text('Watching repo queue'),
        ),
      );
      await tester.pump();
      expect(attached, 'marshal attach ag-coord-1 --host studio-box');
    },
  );

  testWidgets('idle floor without rack omits WorkerRack', (tester) async {
    await pumpKit(
      tester,
      FloorScreen(
        model: idleFloor(withRack: false),
        now: now,
        onNewWorkOrder: () {},
      ),
      width: 1440,
      height: 900,
    );

    expect(find.byType(StateMessage), findsOneWidget);
    expect(find.byType(WorkerRack), findsNothing);
  });

  testWidgets(
    'a populated narrow floor at 390px exposes the host, the filter and New work item',
    (tester) async {
      final floor = sampleFloor();
      String? chosenHost;
      var newWorkOrders = 0;
      await pumpKit(
        tester,
        FloorScreen(
          model: floor,
          now: now,
          foldOverrides: const {'rack': true},
          onNewWorkOrder: () => newWorkOrders++,
          onSelectProject: (_) {},
          onSelectHost: (host) => chosenHost = host,
          onAttachTui: (_) {},
        ),
        width: 390,
        height: 900,
      );

      // Below 760 the one bar is compact (remote-studio F06, F13): its second
      // row says what needs attention on the floor, which host's orders these
      // are, the project filter, and the one primary action.
      expect(find.byType(TopBar), findsOneWidget);
      expect(tester.widget<TopBar>(find.byType(TopBar)).compact, isTrue);
      expect(find.text('Work'), findsWidgets);
      expect(find.text('1 need you · 2 running'), findsOneWidget);
      expect(find.text('All projects'), findsOneWidget);
      expect(find.text('studio-box 2'), findsOneWidget);
      expect(find.text('New work item'), findsOneWidget);

      await tester.tap(find.text('New work item'));
      await tester.pump();
      expect(newWorkOrders, 1);

      // Choosing a host chip narrows the floor to it.
      await tester.tap(find.text('studio-box 2'));
      await tester.pump();
      expect(chosenHost, 'studio-box');
    },
  );

  testWidgets('a decision card names its owner at 390 and 1440', (
    tester,
  ) async {
    for (final width in const [390.0, 1440.0]) {
      final floor = sampleFloor();
      await pumpKit(
        tester,
        FloorScreen(
          model: floor,
          now: now,
          // Every group open, so every host has a row to be named in (D10).
          foldOverrides: const {'queued': false, 'merged': false, 'rack': true},
          onNewWorkOrder: () {},
          onSelectProject: (_) {},
          onSelectHost: (_) {},
          onAttachTui: (_) {},
        ),
        width: width,
        height: 900,
      );

      // Two daemons can hold work whose project roots read the same, so every
      // row says which host it is about at either width (F06, F13).
      final rowTexts = tester
          .widgetList<Text>(
            find.descendant(
              of: find.byType(FloorList),
              matching: find.byType(Text),
            ),
          )
          .map((t) => t.data ?? '')
          .toList();
      for (final host in const ['studio-box', 'mac-mini', 'local']) {
        expect(
          rowTexts.any((t) => t.contains(host)),
          isTrue,
          reason: 'a row names $host at $width',
        );
      }

      // The bar names each host on its own chip at either width: wide they
      // sit in its row, and at 390 the compact bar's second row wraps them
      // (remote-studio F06, F13).
      expect(find.byType(TopBar), findsOneWidget);
      expect(
        tester.widget<TopBar>(find.byType(TopBar)).compact,
        width < Layout.narrow,
      );
      expect(find.text('studio-box 2'), findsOneWidget);
      expect(find.text('mac-mini 1'), findsOneWidget);
    }
  });

  testWidgets(
    'idle narrow floor at 390px omits empty bays and keeps rack when active',
    (tester) async {
      await pumpKit(
        tester,
        FloorScreen(
          model: idleFloor(withRack: true),
          now: now,
          onNewWorkOrder: () {},
          onAttachTui: (_) {},
        ),
        width: 390,
        height: 900,
      );

      expect(find.byType(TopBar), findsOneWidget);
      expect(tester.widget<TopBar>(find.byType(TopBar)).compact, isTrue);
      expect(find.text('Work'), findsWidgets);
      expect(find.text('Nothing on the floor'), findsOneWidget);
      expect(find.byType(StateMessage), findsOneWidget);
      expect(find.text('New work item'), findsOneWidget);
      expect(find.byType(WorkerRack), findsOneWidget);
    },
  );

  testWidgets('tapping rack slot prefers onOpenTranscript over onAttachTui', (
    tester,
  ) async {
    final floor = sampleFloor();
    (String, String)? openedTranscript;
    String? attachedCommand;

    await pumpKit(
      tester,
      FloorScreen(
        model: floor,
        now: now,
        foldOverrides: const {'rack': false, 'rack:parked': false},
        onOpenTranscript: (host, id) => openedTranscript = (host, id),
        onAttachTui: (cmd) => attachedCommand = cmd,
      ),
      width: 1440,
      height: 900,
    );

    final rack = tester.widget<WorkerRack>(find.byType(WorkerRack));
    expect(
      rack.hint,
      'Select a worker to inspect its transcript or copy the TUI command',
    );
    final implSlot = rack.slots.firstWhere((s) => s.role == 'Implementer');
    expect(
      implSlot.tooltip,
      'Implementer on studio-box · Stacked PR DAG & conduits',
    );
    expect(find.text('1 need you · 2 running'), findsOneWidget);

    await tester.tap(
      find.descendant(
        of: find.byType(WorkerRack),
        matching: find.text('Implementer'),
      ),
    );
    await tester.pump();
    expect(openedTranscript, ('studio-box', 'ag-impl'));
    expect(attachedCommand, isNull);
  });

  testWidgets(
    'a parked worker of an order in flight is on the rack, tappable and tipped',
    (tester) async {
      final item = factoryItem(
        id: 'wo-plan22',
        title: 'plan 22',
        state: 'reviewing',
        workers: [
          factoryWorker(
            agentId: 'ag-impl',
            sessionId: 's-impl',
            role: 'implementer',
          ),
          factoryWorker(
            agentId: 'ag-rev',
            sessionId: 's-rev',
            role: 'reviewer',
            parked: true,
          ),
        ],
      );
      final floor = buildFloorModel(
        items: [(host: 'local', item: item)],
        independentAgents: const [],
        hosts: const [],
        needsYouCount: 0,
        readyPullCount: 0,
        spend: const SpendSummary(
          day: '2026-11-17',
          spentUSD: 0,
          capUSD: 10,
          blocked: false,
        ),
      );
      (String, String)? opened;

      await pumpKit(
        tester,
        FloorScreen(
          model: floor,
          now: now,
          foldOverrides: const {'rack': false, 'rack:parked': false},
          onOpenTranscript: (host, id) => opened = (host, id),
        ),
        width: 1440,
        height: 900,
      );

      final rack = tester.widget<WorkerRack>(find.byType(WorkerRack));
      expect(rack.slots.map((s) => s.role), ['Implementer', 'Reviewer']);
      final parked = rack.slots.last;
      expect(parked.parked, isTrue);
      expect(parked.status, Status.idle);
      expect(parked.tooltip, contains('parked'));
      expect(parked.onTap, isNotNull);

      final chip = find.descendant(
        of: find.byType(WorkerRack),
        matching: find.text('Reviewer'),
      );
      expect(chip, findsOneWidget);
      // The tooltip is on the slot's own widget, so a hover or a long press
      // says what the idle dot means.
      expect(
        find.byWidgetPredicate((w) => w is Tip && w.message == parked.tooltip),
        findsWidgets,
      );

      await tester.tap(chip);
      await tester.pump();
      // The same click a live worker's slot makes: it asks for the worker's
      // transcript and starts nothing.
      expect(opened, ('local', 'ag-rev'));
      // A parked worker is not a running one.
      expect(find.text('1 running'), findsOneWidget);
    },
  );

  testWidgets('narrow strip displays the attention line when work is running', (
    tester,
  ) async {
    final floor = sampleFloor();

    await pumpKit(
      tester,
      FloorScreen(model: floor, now: now, onSelectProject: (_) {}),
      width: 390,
      height: 900,
    );

    // The attention line carries the running count: the strip no longer
    // repeats it in a pill of its own.
    expect(find.text('1 need you · 2 running'), findsOneWidget);
    expect(find.text('All projects'), findsOneWidget);
    expect(tester.takeException(), isNull);
  });

  /// One draft of a submission, as the bridge reports a call that carried a
  /// feature's plans: the submission's id and title, and the draft's place.
  FactoryItem submittedDraft(String id, String title, int position) {
    final json = factoryItem(
      id: id,
      title: title,
      state: 'draft',
      project: '/home/u/marshal',
    ).toJson();
    json['submission'] = {
      'id': 'sub-9',
      'title': 'Reliable capture',
      'position': position,
      'size': 3,
    };
    return FactoryItem.fromJson(json);
  }

  /// One draft made on its own without a submission.
  FactoryItem standaloneDraft(String id, String title, {String? createdAt}) {
    final json = factoryItem(
      id: id,
      title: title,
      state: 'draft',
      project: '/home/u/marshal',
    ).toJson();
    if (createdAt != null) json['createdAt'] = createdAt;
    return FactoryItem.fromJson(json);
  }

  FloorModel draftsModel(List<FactoryItem> items) => buildFloorModel(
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
    queueHost: 'studio-box',
  );

  /// A Floor whose only work is one submission's two drafts.
  FloorModel draftFloor() => draftsModel([
    submittedDraft('wo-a', 'First plan', 1),
    submittedDraft('wo-b', 'Second plan', 2),
  ]);

  testWidgets('two drafts offer approve together beside the work item', (
    tester,
  ) async {
    final asked = <String?>[];
    await pumpKit(
      tester,
      FloorScreen(
        model: draftFloor(),
        now: now,
        onNewWorkOrder: () {},
        onApproveTogether: asked.add,
      ),
      width: 1440,
      height: 900,
    );

    // The entry hangs off the telemetry bar's work-order action, and names the
    // drafts-together sheet (queue spec §8). The pumps are explicit: a running
    // host chip pulses, so nothing here settles.
    await tester.tap(
      find.byWidgetPredicate(
        (widget) => widget is IconBtn && widget.tooltip == 'More floor actions',
      ),
    );
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 350));
    await tester.tap(find.text('Approve drafts together'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 350));

    expect(asked, [null]);
  });

  testWidgets('a submission of drafts adds an ask on the Floor', (
    tester,
  ) async {
    final asked = <String?>[];
    await pumpKit(
      tester,
      FloorScreen(
        model: draftFloor(),
        now: now,
        onNewWorkOrder: () {},
        onApproveTogether: asked.add,
      ),
      width: 1440,
      height: 900,
    );

    expect(find.text('Reliable capture: 2 plans to approve'), findsOneWidget);
    expect(find.text('First plan'), findsNothing);
    expect(find.text('Second plan'), findsNothing);
    await tester.tap(find.text('Review the plans'));
    await tester.pump();

    // The ask opens the sheet on its own group, not on every draft.
    expect(asked, ['sub-9']);
  });

  testWidgets(
    'narrow floor at 390px exposes Approve drafts together in the chevron menu',
    (tester) async {
      final asked = <String?>[];
      await pumpKit(
        tester,
        FloorScreen(
          model: draftsModel([
            standaloneDraft('wo-1', 'First standalone'),
            standaloneDraft('wo-2', 'Second standalone'),
          ]),
          now: now,
          onNewWorkOrder: () {},
          onApproveTogether: asked.add,
        ),
        width: 390,
        height: 900,
      );

      expect(tester.takeException(), isNull);
      expect(find.text('New work item'), findsOneWidget);

      await tester.tap(
        find.byWidgetPredicate(
          (widget) =>
              widget is IconBtn && widget.tooltip == 'More floor actions',
        ),
      );
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 350));
      await tester.tap(find.text('Approve drafts together'));
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 350));

      expect(asked, [null]);
    },
  );

  testWidgets(
    'standalone drafts without a submission add an ask on the Floor',
    (tester) async {
      final asked = <String?>[];
      await pumpKit(
        tester,
        FloorScreen(
          model: draftsModel([
            standaloneDraft(
              'wo-1',
              'First standalone',
              createdAt: '2026-11-17T11:45:00Z',
            ),
            standaloneDraft(
              'wo-2',
              'Second standalone',
              createdAt: '2026-11-17T10:30:00Z',
            ),
          ]),
          now: now,
          onNewWorkOrder: () {},
          onApproveTogether: asked.add,
        ),
        width: 1440,
        height: 900,
      );

      expect(find.text('2 drafts to approve'), findsOneWidget);
      expect(find.text('waiting 1h 30m'), findsOneWidget);
      await tester.tap(find.text('Review the drafts'));
      await tester.pump();

      expect(asked, [null]);
    },
  );

  testWidgets(
    'a single standalone draft without a submission adds an ask on the Floor',
    (tester) async {
      final asked = <String?>[];
      await pumpKit(
        tester,
        FloorScreen(
          model: draftsModel([
            standaloneDraft(
              'wo-1',
              'Solo draft',
              createdAt: '2026-11-17T11:15:00Z',
            ),
          ]),
          now: now,
          onNewWorkOrder: () {},
          onApproveTogether: asked.add,
        ),
        width: 1440,
        height: 900,
      );

      expect(find.text('1 draft to approve'), findsOneWidget);
      final card = find.ancestor(
        of: find.text('1 draft to approve'),
        matching: find.byType(AskCard),
      );
      expect(
        find.descendant(of: card, matching: find.text('waiting 45m')),
        findsOneWidget,
      );
      await tester.tap(find.text('Review the draft'));
      await tester.pump();

      expect(asked, [null]);
    },
  );

  testWidgets('mixed submitted and standalone drafts render asks for each', (
    tester,
  ) async {
    final asked = <String?>[];
    await pumpKit(
      tester,
      FloorScreen(
        model: draftsModel([
          submittedDraft('wo-a', 'First plan', 1),
          submittedDraft('wo-b', 'Second plan', 2),
          standaloneDraft('wo-c', 'Solo plan'),
        ]),
        now: now,
        onNewWorkOrder: () {},
        onApproveTogether: asked.add,
      ),
      width: 1440,
      height: 900,
    );

    expect(find.text('Reliable capture: 2 plans to approve'), findsOneWidget);
    expect(find.text('1 draft to approve'), findsOneWidget);

    await tester.tap(find.text('Review the plans'));
    await tester.pump();
    await tester.tap(find.text('Review the draft'));
    await tester.pump();

    expect(asked, ['sub-9', null]);
  });

  // Legibility spec D8: the Floor says when the factory itself is unwell, and
  // says nothing at all when it is not.
  testWidgets('a healthy floor shows no factory health', (tester) async {
    await pumpKit(
      tester,
      FloorScreen(model: sampleFloor(), now: now),
      width: 1440,
      height: 900,
    );

    expect(find.text('Factory health'), findsNothing);
  });

  testWidgets('an unwell factory shows its rows above the assembly line', (
    tester,
  ) async {
    await pumpKit(
      tester,
      FloorScreen(
        model: sampleFloor(
          health: const [
            HealthRow(
              'Scheduler',
              'The factory has stopped on studio-box. '
                  'Nothing moves until the daemon restarts.',
            ),
            HealthRow(
              'Daemon',
              'A new build is waiting to load. '
                  'Run `marshal daemon restart` on studio-box to load it now.',
            ),
          ],
        ),
        now: now,
      ),
      width: 1440,
      height: 900,
    );

    expect(find.text('Factory health'), findsOneWidget);
    expect(
      find.text(
        'The factory has stopped on studio-box. '
        'Nothing moves until the daemon restarts.',
      ),
      findsOneWidget,
    );
    // The block sits above the list it is about: its label is above the rows,
    // not beside or below them.
    final healthTop = tester.getTopLeft(find.text('Factory health')).dy;
    final listTop = tester.getTopLeft(find.byType(FloorList)).dy;
    expect(healthTop, lessThan(listTop));
  });

  testWidgets('an order a daemon update holds shows waiting, not running', (
    tester,
  ) async {
    final held = factoryItem(
      id: 'wo-held',
      title: 'Direct models',
      state: 'implementing',
      project: '/home/u/widgets',
    );
    await pumpKit(
      tester,
      FloorScreen(
        model: buildFloorModel(
          items: [(host: 'local', item: held)],
          independentAgents: const [],
          hosts: const [],
          needsYouCount: 0,
          readyPullCount: 0,
          heldItems: {('local', 'wo-held')},
        ),
        now: now,
        onNewWorkOrder: () {},
        // The item is the pinned panel, which is where the held step's word
        // is drawn now (floor-attention D5, D6).
        pinned: true,
        itemBuilder: floorItemBuilder(now: now),
      ),
      width: 1440,
      height: 900,
    );

    // The row says it waits for the daemon update, in words, rather than
    // reading as a running item: the step is journalled and not started.
    expect(find.text('Waiting for the daemon update'), findsWidgets);
  });

  testWidgets('selected order moves from Implement to Review', (tester) async {
    final workers = [
      factoryWorker(
        agentId: 'ag-impl',
        sessionId: 's-impl',
        role: 'implementer',
      ),
    ];
    final implementing = factoryItem(
      id: 'wo-impl',
      title: 'Stacked PR DAG & conduits',
      state: 'implementing',
      project: '/home/u/marshal',
      workers: workers,
    );
    final reviewing = factoryItem(
      id: 'wo-impl',
      title: 'Stacked PR DAG & conduits',
      state: 'reviewing',
      project: '/home/u/marshal',
      version: 2,
      workers: workers,
    );
    late final ModelFixture fixture;
    late final FactoryStore factory;
    await tester.runAsync(() async {
      fixture = await ModelFixture.start([
        FixtureHost(
          name: 'local',
          factoryItems: [implementing],
          factoryStatuses: {
            'wo-impl': FactoryItemStatus(
              itemID: 'wo-impl',
              retryNeedsRounds: false,
              unpushed: 0,
              unpushedKnown: false,
              observedAt: '2026-11-17T09:45:00Z',
              waitingSince: '2026-11-17T09:45:00Z',
              held: const FactoryHold(
                reason: 'daemon_update',
                step: 'review',
                until: '0001-01-01T00:00:00Z',
              ),
            ),
          },
        ),
      ]);
      factory = FactoryStore(fixture.registry, now: fixture.clock.now);
    });
    addTearDown(factory.dispose);
    await tester.runAsync(() => factory.refresh('local'));

    // The fake bridge accepts the SSE connection in the real I/O zone. Once
    // it is listening, a heartbeat puts the shared stream live; the frame is
    // written only after that, so it cannot be lost to a buffering reader.
    await tester.runAsync(() async {
      await eventually(
        () => fixture.requests('local').any((r) => r.uri == '/api/events'),
      );
      fixture.frames['local']!.write(': hb\n\n');
      await eventually(() => fixture.store.reach('local') == HostReach.live);
    });
    await tester.pump();

    // The bridge answers the next list with the item moved on, as its summary,
    // and the item by id (the order is selected, so the floor holds it open)
    // as the whole record.
    fixture.serve('local', '/api/factory/items', {
      'items': [factorySummaryJson(reviewing)],
    });
    fixture.serve('local', '/api/factory/items/wo-impl', {
      'item': reviewing.toJson(),
    });
    await pumpKit(
      tester,
      _LiveFactoryFloor(store: factory, now: now, selectedItemId: 'wo-impl'),
      width: 1440,
      height: 900,
    );

    FloorListRow rowOf() => tester
        .widget<FloorList>(find.byType(FloorList))
        .groups
        .expand((group) => group.rows)
        .singleWhere((row) => row.order.item.id == 'wo-impl');

    // One row, in Implement, and the daemon-update hold does not hide it: the
    // list says who has the next move, so a held item still has a row.
    expect(rowOf().order.stage.name, 'implement');
    expect(factory.isHeld('local', 'wo-impl'), isTrue);

    final listBefore = fixture
        .requests('local')
        .where((request) => request.uri.startsWith('/api/factory/items?'))
        .length;
    await tester.runAsync(() async {
      fixture.delta('local', {
        'kind': 'factory_item',
        'itemId': 'wo-impl',
        'version': 2,
      });
      await eventually(
        () =>
            fixture
                .requests('local')
                .where(
                  (request) => request.uri.startsWith('/api/factory/items?'),
                )
                .length >
            listBefore,
        reason:
            'the FakeStream frame asked for the list again, as the item is not '
            'held open; requests '
            '${fixture.requests('local').map((request) => request.uri).toList()}, '
            '${factory.byId('local', 'wo-impl')}, state ${fixture.store.reach('local')}',
      );
      await eventually(
        () => factory.byId('local', 'wo-impl')?.version == 2,
        reason: 'the list answered the item that moved',
      );
      await settle();
    });
    await tester.pump();

    // The store answered the item that moved, so the one row is now in Review.
    expect(rowOf().order.stage.name, 'review');
    // A daemon-update hold makes the item wait, but does not gate its row.
    expect(factory.isHeld('local', 'wo-impl'), isTrue);
    expect(
      tester
          .widget<FloorList>(find.byType(FloorList))
          .groups
          .expand((group) => group.rows)
          .where((row) => row.order.item.id == 'wo-impl'),
      hasLength(1),
    );
  });
  // Fast restart R5/R8: the restart row's *Pause running work now*, and the
  // sheet that says what it does — or shows the command on a host that does
  // not let this Studio ask.
  testWidgets('the pause sheet names the turns and asks once', (tester) async {
    var asked = 0;
    await pumpKit(
      tester,
      FloorScreen(
        model: sampleFloor(
          health: const [
            HealthRow(
              'Daemon',
              'Restarting to 1.1.0 — waiting for 2 running turns.',
              pause: HealthPause(
                host: 'studio-box',
                drainId: 'op-1',
                turns: 2,
                permitted: true,
              ),
            ),
          ],
        ),
        now: now,
        onPauseRunningWork: (_) async => asked++,
      ),
      width: 1440,
      height: 900,
    );

    await tester.tap(find.widgetWithText(Btn, 'Pause running work now'));
    // The Floor's pulse never settles, so the sheet's own entrance is waited
    // out rather than pumped until quiet.
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 400));
    expect(
      find.textContaining(
        'Each of the 2 worker turns stops after its current '
        'tool call',
      ),
      findsOneWidget,
    );
    expect(asked, 0, reason: 'a sheet asks first; nothing is sent yet');

    await tester.tap(find.widgetWithText(Btn, 'Pause 2 turns'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 400));
    expect(asked, 1);
  });

  testWidgets('without the opt-in the sheet shows the command', (tester) async {
    await pumpKit(
      tester,
      FloorScreen(
        model: sampleFloor(
          health: const [
            HealthRow(
              'Daemon',
              'Restarting to 1.1.0 — waiting for 1 running turn.',
              pause: HealthPause(
                host: 'studio-box',
                drainId: 'op-1',
                turns: 1,
                permitted: false,
              ),
            ),
          ],
        ),
        now: now,
        onPauseRunningWork: (_) async {},
      ),
      width: 1440,
      height: 900,
    );

    await tester.tap(find.widgetWithText(Btn, 'Pause running work now'));
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 400));
    expect(
      find.text('marshal daemon restart --yield-drain op-1'),
      findsOneWidget,
    );
    expect(find.textContaining('does not let this Studio ask'), findsOneWidget);
  });
}

/// A Floor over a live [FactoryStore]: the screen rebuilds as the store does,
/// so a bridge update is what moves a row from one stage to the next.
class _LiveFactoryFloor extends StatefulWidget {
  const _LiveFactoryFloor({
    required this.store,
    required this.now,
    required this.selectedItemId,
  });

  final FactoryStore store;
  final DateTime now;
  final String selectedItemId;

  @override
  State<_LiveFactoryFloor> createState() => _LiveFactoryFloorState();
}

class _LiveFactoryFloorState extends State<_LiveFactoryFloor> {
  @override
  void initState() {
    super.initState();
    widget.store.addListener(_changed);
  }

  @override
  void dispose() {
    widget.store.removeListener(_changed);
    super.dispose();
  }

  void _changed() {
    if (mounted) setState(() {});
  }

  @override
  Widget build(BuildContext context) {
    final items = [
      for (final item in widget.store.items(host: 'local'))
        (host: 'local', item: item),
    ];
    final model = buildFloorModel(
      items: items,
      independentAgents: const [],
      hosts: [
        HostCapacity(
          host: 'local',
          reach: HostReach.live,
          lastContact: widget.now,
          threads: 1,
          needsYou: 0,
        ),
      ],
      needsYouCount: 1,
      readyPullCount: 1,
      selectedItemId: widget.selectedItemId,
      heldItems: widget.store.heldItems,
      now: widget.now,
    );
    // Who has each item's next move, exactly as the shell reads it.
    final statuses = {
      for (final entry in items)
        ('local', entry.item.id): ?widget.store.statusOf(
          'local',
          entry.item.id,
        ),
    };
    return FloorScreen(
      model: model,
      now: widget.now,
      groups: floorListGroups(
        model.allOrders,
        statuses,
        FloorGrouping.waitingOn,
        widget.now,
      ),
      onNewWorkOrder: () {},
    );
  }
}
