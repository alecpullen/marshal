import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/host.dart';
import 'package:marshal_app/src/model/factory_store.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/overview_model.dart';
import 'package:marshal_app/src/model/thread_ref.dart';
import 'package:marshal_app/src/model/work_item_model.dart' show Stage;
import 'package:marshal_app/src/ui/floor/floor_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/kit.dart';

typedef _CardKey = (String host, String itemId);

_CardKey _cardKey(OrderCard card) => (card.key! as ValueKey).value as _CardKey;

Map<String, PipelineBay> _baysByLabel(WidgetTester tester) => {
  for (final bay in tester.widgetList<PipelineBay>(find.byType(PipelineBay)))
    bay.label: bay,
};

List<_CardKey> _orderIds(PipelineBay bay) => [
  for (final child in bay.children) _cardKey(child as OrderCard),
];

int _replacedBayCount(
  Map<String, PipelineBay> before,
  Map<String, PipelineBay> after,
) => after.entries
    .where((entry) => !identical(before[entry.key], entry.value))
    .length;

Future<Map<String, PipelineBay>> _pumpBays(
  WidgetTester tester,
  FloorModel model,
) async {
  await pumpKit(
    tester,
    FloorScreen(
      model: model,
      now: DateTime.utc(2026, 11, 17, 12),
      onSelectOrder: (_, _) {},
      onAttachTui: (_) {},
    ),
    width: 1440,
    height: 900,
  );
  return _baysByLabel(tester);
}

FloorModel fiveStageFloor({
  String implementState = 'implementing',
  bool holdChecks = false,
}) {
  const host = 'studio-box';
  const project = '/home/u/marshal';
  final now = DateTime.utc(2026, 11, 17, 12);
  FactoryItem item(String id, String title, String state, DateTime updatedAt) =>
      factoryItem(
        id: id,
        title: title,
        state: state,
        project: project,
        updatedAt: updatedAt,
      );
  return buildFloorModel(
    items: [
      (
        host: host,
        item: item(
          'wo-plan',
          'Plan item',
          'draft',
          now.subtract(const Duration(minutes: 40)),
        ),
      ),
      (
        host: host,
        item: item(
          'wo-impl',
          'Implement item',
          implementState,
          now.subtract(const Duration(minutes: 30)),
        ),
      ),
      (
        host: host,
        item: item(
          'wo-check',
          'Checks item',
          'checking',
          now.subtract(const Duration(minutes: 20)),
        ),
      ),
      (
        host: host,
        item: item(
          'wo-rev',
          'Review item',
          'reviewing',
          now.subtract(const Duration(minutes: 10)),
        ),
      ),
      (host: host, item: item('wo-ready', 'Ready item', 'ready', now)),
    ],
    independentAgents: const [],
    hosts: [
      HostCapacity(
        host: host,
        reach: HostReach.live,
        lastContact: now,
        threads: 1,
        needsYou: 0,
      ),
    ],
    needsYouCount: 0,
    readyPullCount: 0,
    selectedItemId: 'wo-impl',
    heldItems: holdChecks
        ? const {(host, 'wo-check')}
        : const <(String, String)>{},
  );
}

Future<Map<_CardKey, OrderCard>> _pumpCards(
  WidgetTester tester,
  FloorModel model, {
  void Function(String host, String itemId)? onSelectOrder,
}) async {
  await pumpKit(
    tester,
    FloorScreen(
      model: model,
      now: DateTime.utc(2026, 11, 17, 12),
      onSelectOrder: onSelectOrder,
      onAttachTui: (_) {},
    ),
    width: 1440,
    height: 900,
  );
  return {
    for (final card in tester.widgetList<OrderCard>(find.byType(OrderCard)))
      _cardKey(card): card,
  };
}

FloorModel twoOrderFloor(String firstAsk) => buildFloorModel(
  items: [
    (
      host: 'host-a',
      item: factoryItem(
        id: 'wo-a',
        title: 'Alpha',
        state: 'needs_input',
        project: '/home/u/a',
        decision: FactoryDecision.fromJson({
          'id': 'dec-a',
          'kind': 'recovery',
          'question': firstAsk,
          'reason': '',
          'effectId': 'effect-a',
          'createdAt': '2026-11-17T11:30:00Z',
        }),
      ),
    ),
    (
      host: 'host-b',
      item: factoryItem(
        id: 'wo-b',
        title: 'Neighbour',
        state: 'ready',
        project: '/home/u/b',
      ),
    ),
  ],
  independentAgents: const [],
  hosts: const [],
  needsYouCount: 0,
  readyPullCount: 2,
  selectedItemId: 'wo-b',
);

FloorModel duplicateIdFloor({required String newerHost}) => buildFloorModel(
  items: [
    (
      host: 'host-a',
      item: factoryItem(
        id: 'wo-shared',
        title: 'Shared item',
        state: 'ready',
        project: '/home/u/shared',
        updatedAt: newerHost == 'host-a'
            ? DateTime.utc(2026, 11, 17, 12)
            : DateTime.utc(2026, 11, 17, 11),
      ),
    ),
    (
      host: 'host-b',
      item: factoryItem(
        id: 'wo-shared',
        title: 'Shared item',
        state: 'ready',
        project: '/home/u/shared',
        updatedAt: newerHost == 'host-b'
            ? DateTime.utc(2026, 11, 17, 12)
            : DateTime.utc(2026, 11, 17, 11),
      ),
    ),
  ],
  independentAgents: const [],
  hosts: const [],
  needsYouCount: 0,
  readyPullCount: 2,
  selectedItemId: 'wo-shared',
);

/// The smallest live-store wiring the Floor needs: rebuild its immutable
/// model from the store whenever the store answers a read. The two counts are
/// the inbox and pull counts a caller owns; membership changes never reset
/// them.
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
    final model = buildFloorModel(
      items: [
        for (final item in widget.store.items(host: 'local'))
          (host: 'local', item: item),
      ],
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
    );
    return FloorScreen(model: model, now: widget.now, onNewWorkOrder: () {});
  }
}

void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  FloorModel sampleFloor({List<HealthRow> health = const []}) {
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
      selectedItemId: 'wo-impl',
      health: health,
    );
  }

  testWidgets('one update keeps neighbouring cards', (tester) async {
    final floor = twoOrderFloor('First ask');
    final first = await _pumpCards(tester, floor);
    final repeated = await _pumpCards(tester, floor);

    expect(repeated.length, 2);
    for (final entry in first.entries) {
      expect(repeated[entry.key], same(entry.value));
    }

    final changed = await _pumpCards(tester, twoOrderFloor('Second ask'));
    final changedKey = ('host-a', 'wo-a');
    final neighbourKey = ('host-b', 'wo-b');
    expect(changed[changedKey], isNot(same(first[changedKey])));
    expect(changed[neighbourKey], same(first[neighbourKey]));
  });

  testWidgets('move reuses untouched bays', (tester) async {
    final baseline = await _pumpBays(tester, fiveStageFloor());
    expect(baseline.keys, ['Plan', 'Implement', 'Checks', 'Review', 'Ready']);
    expect(baseline['Implement']!.count, 1);
    expect(baseline['Review']!.count, 1);

    final moved = await _pumpBays(
      tester,
      fiveStageFloor(implementState: 'reviewing'),
    );
    expect(_replacedBayCount(baseline, moved), 2);
    for (final label in ['Plan', 'Checks', 'Ready']) {
      expect(moved[label], same(baseline[label]), reason: label);
    }
    for (final label in ['Implement', 'Review']) {
      expect(moved[label], isNot(same(baseline[label])), reason: label);
    }
    expect(moved['Implement']!.count, 0);
    expect(moved['Implement']!.children, isEmpty);
    expect(moved['Review']!.count, 2);
    expect(_orderIds(moved['Review']!), [
      const ('studio-box', 'wo-rev'),
      const ('studio-box', 'wo-impl'),
    ]);

    final statusChanged = await _pumpBays(
      tester,
      fiveStageFloor(implementState: 'reviewing', holdChecks: true),
    );
    expect(_replacedBayCount(moved, statusChanged), 1);
    expect(statusChanged['Checks'], isNot(same(moved['Checks'])));
    for (final label in ['Plan', 'Implement', 'Review', 'Ready']) {
      expect(statusChanged[label], same(moved[label]), reason: label);
    }
    expect(statusChanged['Checks']!.count, 1);
    expect(_orderIds(statusChanged['Checks']!), [
      const ('studio-box', 'wo-check'),
    ]);
    expect(statusChanged['Review']!.count, 2);
    expect(_orderIds(statusChanged['Review']!), [
      const ('studio-box', 'wo-rev'),
      const ('studio-box', 'wo-impl'),
    ]);

    final identical = await _pumpBays(
      tester,
      fiveStageFloor(implementState: 'reviewing', holdChecks: true),
    );
    expect(_replacedBayCount(statusChanged, identical), 0);
    for (final label in ['Plan', 'Implement', 'Checks', 'Review', 'Ready']) {
      expect(identical[label], same(statusChanged[label]), reason: label);
    }
    expect(identical['Implement']!.count, 0);
    expect(identical['Review']!.count, 2);
    expect(_orderIds(identical['Review']!), [
      const ('studio-box', 'wo-rev'),
      const ('studio-box', 'wo-impl'),
    ]);
  });

  testWidgets('same ID on two hosts', (tester) async {
    (String, String)? tapped;
    final cards = await _pumpCards(
      tester,
      duplicateIdFloor(newerHost: 'host-a'),
      onSelectOrder: (host, id) => tapped = (host, id),
    );
    final hostAKey = ('host-a', 'wo-shared');
    final hostBKey = ('host-b', 'wo-shared');

    expect(cards.length, 2);
    expect(cards[hostAKey]!.selected, isTrue);
    expect(cards[hostBKey]!.selected, isFalse);

    final hostBCard = find.byWidgetPredicate(
      (widget) => widget is OrderCard && _cardKey(widget) == hostBKey,
    );
    await tester.ensureVisible(hostBCard);
    await tester.tap(hostBCard);
    await tester.pump();
    expect(tapped, ('host-b', 'wo-shared'));
  });

  testWidgets('selection invalidates both cards', (tester) async {
    final first = await _pumpCards(
      tester,
      duplicateIdFloor(newerHost: 'host-a'),
    );
    final second = await _pumpCards(
      tester,
      duplicateIdFloor(newerHost: 'host-b'),
    );
    final hostAKey = ('host-a', 'wo-shared');
    final hostBKey = ('host-b', 'wo-shared');

    expect(second[hostAKey], isNot(same(first[hostAKey])));
    expect(second[hostBKey], isNot(same(first[hostBKey])));
    expect(second[hostAKey]!.selected, isFalse);
    expect(second[hostBKey]!.selected, isTrue);
  });

  testWidgets('renders all 5 pipeline bays, worker rack and inspector', (
    tester,
  ) async {
    final floor = sampleFloor();
    await pumpKit(
      tester,
      FloorScreen(
        model: floor,
        now: now,
        onNewWorkOrder: () {},
        onSelectProject: (_) {},
        onAttachTui: (_) {},
      ),
      width: 1440,
      height: 900,
    );

    expect(find.text('Factory floor'), findsOneWidget);
    expect(find.text('PLAN'), findsOneWidget);
    expect(find.text('IMPLEMENT'), findsOneWidget);
    expect(find.text('CHECKS'), findsOneWidget);
    expect(find.text('REVIEW'), findsOneWidget);
    expect(find.text('READY'), findsOneWidget);

    expect(find.byType(OrderCard), findsNWidgets(4));
    // The order graph is gone from the assembly line (factory-floor.md §7).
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
      tester.widget<TelemetryBar>(find.byType(TelemetryBar)).subtitle,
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
        FloorScreen(model: model, now: now, onNewWorkOrder: () {}),
        width: 1440,
        height: 900,
      );

      final bays = tester.widgetList<PipelineBay>(find.byType(PipelineBay));
      expect(bays.map((b) => b.label), [
        'Plan',
        'Implement',
        'Checks',
        'Review',
        'Ready',
      ]);
      expect(bays.map((b) => b.ordinal), ['01', '02', '03', '04', '05']);
      expect(bays.map((b) => b.count), [0, 0, 3, 1, 0]);

      expect(find.text('1 of 2 checks passed'), findsOneWidget);
      expect(find.text('Waiting for checks to start'), findsOneWidget);
      expect(find.text('Reviewing'), findsOneWidget);

      // The failed check reads in the error colour; the others do not.
      final e = tokens();
      Color? colourOf(String text) => tester
          .widget<Text>(
            find.descendant(
              of: find.byType(OrderCard),
              matching: find.text(text),
            ),
          )
          .style
          ?.color;
      expect(colourOf('1 of 2 checks passed · 1 failed'), e.err);
      expect(colourOf('1 of 2 checks passed'), isNot(e.err));
    },
  );

  testWidgets(
    'tapping OrderCard fires onSelectOrder and rack slot fires onAttachTui',
    (tester) async {
      final floor = sampleFloor();
      (String, String)? selectedOrder;
      String? attachedCommand;

      await pumpKit(
        tester,
        FloorScreen(
          model: floor,
          now: now,
          onSelectOrder: (host, id) => selectedOrder = (host, id),
          onAttachTui: (cmd) => attachedCommand = cmd,
        ),
        width: 1440,
        height: 900,
      );

      await tester.tap(
        find.descendant(
          of: find.byType(OrderCard),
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
    'tapping an order card at 800px selects it and opens the inspector Sheet',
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
        ),
        width: 800,
        height: 900,
      );

      await tester.tap(
        find.descendant(
          of: find.byType(OrderCard),
          matching: find.text('Draft intake workflow'),
        ),
      );
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 400));

      expect(selected, ('studio-box', 'wo-plan'));
      expect(find.byType(Sheet), findsOneWidget);
    },
  );

  testWidgets(
    'tapping an order card at 390px opens the inspector Sheet with its asks',
    (tester) async {
      final floor = sampleFloor();

      await pumpKit(
        tester,
        FloorScreen(
          model: floor,
          now: now,
          onSelectOrder: (_, _) {},
          onAttachTui: (_) {},
        ),
        width: 390,
        height: 844,
      );

      final card = find.descendant(
        of: find.byType(OrderCard),
        matching: find.text('Ship worker rack slots'),
      );
      await tester.scrollUntilVisible(card, 200);
      await tester.tap(card);
      await tester.pump();
      await tester.pump(const Duration(milliseconds: 400));

      expect(find.byType(Sheet), findsOneWidget);
      expect(find.byType(StageStrip), findsOneWidget);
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
        of: find.byType(OrderCard),
        matching: find.text('Draft intake workflow'),
      ),
    );
    await tester.pump();
    await tester.pump(const Duration(milliseconds: 400));

    expect(selected, ('studio-box', 'wo-plan'));
    expect(find.byType(Sheet), findsNothing);
  });

  testWidgets('the assembly line is not capped at half the floor at 1440x900', (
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

    // The assembly line's scroll area runs down to the rack: more than the
    // half of the floor the order graph used to leave it.
    final line = tester.getRect(
      find
          .ancestor(
            of: find.byType(PipelineBay).first,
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
        expect(find.byType(PipelineBay), findsNWidgets(5));
        expect(find.byType(OrderCard), findsNothing);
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

    expect(find.byType(OrderCard), findsWidgets);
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
    'idle floor on desktop keeps 5 empty bays, empty state, active rack, and one CTA',
    (tester) async {
      String? attached;
      var newWorkOrderTaps = 0;

      await pumpKit(
        tester,
        FloorScreen(
          model: idleFloor(withRack: true),
          now: now,
          onNewWorkOrder: () => newWorkOrderTaps++,
          onAttachTui: (cmd) => attached = cmd,
        ),
        width: 1440,
        height: 900,
      );

      expect(find.byType(TelemetryBar), findsOneWidget);
      expect(find.byType(PipelineBay), findsNWidgets(5));
      expect(find.text('PLAN'), findsOneWidget);
      expect(find.text('IMPLEMENT'), findsOneWidget);
      expect(find.text('CHECKS'), findsOneWidget);
      expect(find.text('REVIEW'), findsOneWidget);
      expect(find.text('READY'), findsOneWidget);
      expect(find.text('Nothing in this station'), findsNWidgets(5));
      expect(find.byType(OrderCard), findsNothing);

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

    expect(find.byType(PipelineBay), findsNWidgets(5));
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
          onNewWorkOrder: () => newWorkOrders++,
          onSelectProject: (_) {},
          onSelectHost: (host) => chosenHost = host,
          onAttachTui: (_) {},
        ),
        width: 390,
        height: 900,
      );

      // The wide telemetry bar is not drawn below 760; the compact strip says
      // the same things at 390 (remote-studio F06, F13): what needs attention
      // on the floor, which host's orders these are, the project filter, and
      // the one primary action.
      expect(find.byType(TelemetryBar), findsNothing);
      expect(find.text('Factory floor'), findsNothing);
      expect(find.text('1 need you · 2 running'), findsOneWidget);
      expect(find.text('All projects'), findsOneWidget);
      expect(find.text('All hosts'), findsOneWidget);
      expect(find.text('New work item'), findsOneWidget);

      await tester.tap(find.text('New work item'));
      await tester.pump();
      expect(newWorkOrders, 1);

      // Choosing a host narrows the floor to it, and names the choice.
      await tester.tap(find.text('All hosts'));
      await tester.pump();
      await tester.tap(find.text('studio-box').last);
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
          onNewWorkOrder: () {},
          onSelectProject: (_) {},
          onSelectHost: (_) {},
          onAttachTui: (_) {},
        ),
        width: width,
        height: 900,
      );

      // Two daemons can hold work whose project roots read the same, so the
      // card says which host it is about at either width (F06, F13).
      final cards = tester
          .widgetList<OrderCard>(find.byType(OrderCard))
          .map((card) => card.project)
          .toSet();
      expect(cards, contains('marshal · studio-box'), reason: 'at $width');
      expect(cards, contains('widgets · mac-mini'), reason: 'at $width');
      expect(cards, contains('widgets · local'), reason: 'at $width');

      // A wide floor keeps the host chips in the bar and the 390 strip keeps
      // the switcher: either way the operator can pick the host. The wide bar
      // names each host on its own chip; the narrow strip names the current
      // choice and offers the rest (remote-studio F06, F13).
      if (width == 1440) {
        expect(find.byType(TelemetryBar), findsOneWidget);
        expect(find.text('studio-box 2'), findsOneWidget);
        expect(find.text('mac-mini 1'), findsOneWidget);
      } else {
        expect(find.text('All hosts'), findsOneWidget);
      }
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

      expect(find.byType(TelemetryBar), findsNothing);
      expect(find.text('Factory floor'), findsNothing);
      expect(find.text('Nothing on the floor'), findsOneWidget);
      expect(find.byType(PipelineBay), findsNothing);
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
        onOpenTranscript: (host, id) => openedTranscript = (host, id),
        onAttachTui: (cmd) => attachedCommand = cmd,
      ),
      width: 1440,
      height: 900,
    );

    final rack = tester.widget<WorkerRack>(find.byType(WorkerRack));
    expect(
      rack.hint,
      'Click a worker to inspect transcript or copy TUI command',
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
          onOpenTranscript: (host, id) => opened = (host, id),
        ),
        width: 1440,
        height: 900,
      );

      final rack = tester.widget<WorkerRack>(find.byType(WorkerRack));
      expect(rack.slots.map((s) => s.role), [
        'Implementer',
        'Reviewer · parked',
      ]);
      final parked = rack.slots.last;
      expect(parked.status, Status.idle);
      expect(parked.tooltip, contains('parked'));
      expect(parked.onTap, isNotNull);

      final chip = find.descendant(
        of: find.byType(WorkerRack),
        matching: find.text('Reviewer · parked'),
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
        (widget) =>
            widget is IconBtn && widget.tooltip == 'More work item actions',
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
              widget is IconBtn && widget.tooltip == 'More work item actions',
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

    expect(find.text('FACTORY HEALTH'), findsNothing);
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

    expect(find.text('FACTORY HEALTH'), findsOneWidget);
    expect(
      find.text(
        'The factory has stopped on studio-box. '
        'Nothing moves until the daemon restarts.',
      ),
      findsOneWidget,
    );
    // The block sits above the line it is about: its label is above the first
    // stage column, not beside or below it.
    final healthTop = tester.getTopLeft(find.text('FACTORY HEALTH')).dy;
    final firstStageTop = tester.getTopLeft(find.text('PLAN')).dy;
    expect(healthTop, lessThan(firstStageTop));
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
      ),
      width: 1440,
      height: 900,
    );

    final card = tester.widget<OrderCard>(find.byType(OrderCard));
    expect(card.status, Status.idle);
    expect(card.summaryStatus, Status.idle);
    expect(card.summaryLabel, 'Waiting for the daemon update');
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
              held: const FactoryHold(reason: 'daemon_update', step: 'review'),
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

    int bayCount(String label) => tester
        .widgetList<PipelineBay>(find.byType(PipelineBay))
        .firstWhere((bay) => bay.label == label)
        .count;

    expect(find.byType(OrderCard), findsOneWidget);
    expect(bayCount('Implement'), 1);
    expect(bayCount('Review'), 0);
    expect(
      tester.widget<StageStrip>(find.byType(StageStrip)).current,
      Stage.implement.index,
    );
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

    expect(find.byType(OrderCard), findsOneWidget);
    expect(bayCount('Implement'), 0);
    expect(bayCount('Review'), 1);
    expect(
      tester.widget<StageStrip>(find.byType(StageStrip)).current,
      Stage.review.index,
    );
    // A daemon-update hold makes the order wait, but does not gate its card.
    expect(factory.isHeld('local', 'wo-impl'), isTrue);
    expect(find.byType(OrderCard), findsOneWidget);
  });
}
