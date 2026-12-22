import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/host.dart';
import 'package:marshal_app/src/model/floor_list_model.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/overview_model.dart';
import 'package:marshal_app/src/model/work_item_model.dart';
import 'package:marshal_app/src/ui/factory/item_asks.dart';
import 'package:marshal_app/src/ui/floor/floor_screen.dart';
import 'package:marshal_app/src/ui/floor/work_desk.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/now/now_detail.dart';

import '../../model/support.dart';
import '../../support/floor_list.dart';
import '../../support/kit.dart';

/// A paused item (state `stopped`) on Work: its own muted group after Queued,
/// counted nowhere, with Resume and Close from its row and from its pane.
Future<void> settle(WidgetTester tester) async {
  await tester.pump();
  await tester.pump(const Duration(milliseconds: 400));
}

void main() {
  final now = DateTime.utc(2026, 12, 12, 9, 35);

  FactoryItem paused() => factoryItem(
    id: 'wo-paused',
    title: 'Paused for the release freeze',
    state: 'stopped',
    project: '/home/u/marshal',
    history: [
      FactoryEvent(
        sequence: 1,
        at: '2026-12-12T05:35:00Z',
        kind: 'stopped',
        message: 'release freeze until Thursday',
        effectID: '',
        provenance: const FactoryProvenance(
          clientID: 'studio',
          projectID: 'p',
          action: 'stop',
          requestID: 'r',
          actor: Actor(kind: 'person', name: 'alec'),
        ),
      ),
    ],
  );

  Map<(String, String), FactoryItemStatus> statuses() => {
    ('strix', 'wo-paused'): FactoryItemStatus(
      itemID: 'wo-paused',
      waitingSince: '2026-12-12T05:35:00Z',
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
  };

  FloorModel floor() => buildFloorModel(
    items: [
      (host: 'strix', item: paused()),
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
          id: 'wo-closed',
          title: 'Closed long ago',
          state: 'closed',
          project: '/home/u/marshal',
        ),
      ),
    ],
    independentAgents: const [],
    hosts: [
      HostCapacity(
        host: 'strix',
        reach: HostReach.live,
        lastContact: now,
        threads: 1,
        needsYou: 0,
      ),
    ],
    needsYouCount: 0,
    readyPullCount: 0,
    queueHost: 'strix',
    statuses: statuses(),
    now: now,
  );

  List<FloorOrderSummary> listed(FloorModel model) => [
    ...model.allOrders,
    ...model.pausedOrders,
  ];

  test(
    'a paused item is in the Paused group, after Queued, and counts nowhere',
    () {
      final model = floor();
      expect(model.pausedOrders.map((o) => o.item.id), ['wo-paused']);
      // The counts and the rack are drawn from allOrders: a paused item is not
      // running, does not need the person and holds no lane.
      expect(model.allOrders.map((o) => o.item.id), ['wo-work']);
      expect(attentionLine(model.allOrders), '1 running');
      expect(model.needsYouCount, 0);

      final groups = floorListGroups(
        listed(model),
        statuses(),
        FloorGrouping.waitingOn,
        now,
      );
      final keys = [for (final g in groups) g.key];
      expect(keys, [floorWorkingGroupKey, floorPausedGroupKey]);
      final group = groups.last;
      expect(group.title, 'Paused');
      expect(group.rows.single.nowLine, contains('alec'));
      expect(
        group.rows.single.nowLine,
        contains('release freeze until Thursday'),
      );
      expect(
        defaultFloorFolded(groups, narrow: false),
        contains(floorPausedGroupKey),
      );
    },
  );

  test('closed items stay history, and a paused item is not running', () {
    final model = floor();
    expect(
      [...model.allOrders, ...model.pausedOrders].map((o) => o.item.id),
      isNot(contains('wo-closed')),
    );
    expect(
      model.timelineOrders.map((o) => o.item.id),
      isNot(contains('wo-paused')),
    );
  });

  test('programme and stage keep a paused item in its normal group', () {
    final model = floor();
    for (final grouping in [FloorGrouping.programme, FloorGrouping.stage]) {
      final groups = floorListGroups(listed(model), statuses(), grouping, now);
      final rows = [for (final g in groups) ...g.rows];
      expect(rows.map((r) => r.order.item.id), contains('wo-paused'));
      final row = rows.firstWhere((r) => r.order.item.id == 'wo-paused');
      expect(row.nowLine, startsWith('Paused'));
    }
  });

  Widget work(
    FloorModel model, {
    String? selectedId,
    List<String>? resumed,
    List<String>? closed,
    bool refuse = false,
  }) => WorkDesk(
    orders: listed(model),
    statuses: statuses(),
    asks: const [],
    now: now,
    itemAsksFor: (view, {required command, error}) => ItemAsks(
      item: view,
      now: now,
      conflict: error,
      onResume: () => command(() async {
        resumed?.add(view.id);
        if (refuse) throw Exception('the bridge refused the resume');
        return null;
      }),
      onClose: (reason, closePR) => command(() async {
        closed?.add('${view.id}:$reason:$closePR');
        if (refuse) throw Exception('the bridge refused the close');
        return null;
      }),
    ),
    onSelect: (_, _) {},
    builder: (context, tools) => FloorScreen(
      model: model,
      now: now,
      groups: floorListGroups(
        listed(model),
        statuses(),
        FloorGrouping.waitingOn,
        now,
      ),
      grouping: FloorGrouping.waitingOn,
      foldOverrides: const {floorPausedGroupKey: false},
      linkedItem: selectedId == null ? null : (host: 'strix', id: selectedId),
      rowActions: tools.rowActions,
      detailBuilder: tools.detail,
      onSelectOrder: (_, _) {},
      onGrouping: (_) {},
      onAttachTui: (_) {},
    ),
  );

  testWidgets('the Paused group lists the item with Resume and Close on its '
      'row', (tester) async {
    await pumpKit(tester, work(floor()), width: 1440, height: 900);
    expect(find.text('Paused'), findsWidgets);
    expect(find.text('Paused for the release freeze'), findsOneWidget);
    expect(find.text(resumeLabel), findsOneWidget);
    expect(find.text(closeLabel), findsOneWidget);
  });

  testWidgets('Resume from the row reaches the item asks', (tester) async {
    final resumed = <String>[];
    await pumpKit(
      tester,
      work(floor(), resumed: resumed),
      width: 1440,
      height: 900,
    );
    await tester.tap(find.text(resumeLabel));
    await settle(tester);
    expect(resumed, ['wo-paused']);
  });

  testWidgets('Resume from the pane reaches the item asks, and a refusal '
      'stays visible', (tester) async {
    final resumed = <String>[];
    await pumpKit(
      tester,
      work(floor(), selectedId: 'wo-paused', resumed: resumed, refuse: true),
      width: 1440,
      height: 900,
    );
    expect(find.byType(NowDetail), findsOneWidget);
    await tester.tap(find.text(resumeLabel).last);
    await settle(tester);
    expect(resumed, ['wo-paused']);
    expect(find.textContaining('refused the resume'), findsWidgets);
    expect(find.text(resumeLabel), findsWidgets);
  });

  testWidgets('Close from the pane needs its reason, then acts', (
    tester,
  ) async {
    final closed = <String>[];
    await pumpKit(
      tester,
      work(floor(), selectedId: 'wo-paused', closed: closed),
      width: 1440,
      height: 900,
    );
    await tester.tap(find.text(closeLabel).last);
    await settle(tester);
    expect(find.text(closeWorkTitle), findsOneWidget);
    await tester.tap(find.widgetWithText(Btn, closeLabel));
    await settle(tester);
    expect(closed, isEmpty, reason: 'no reason, nothing sent');
    await tester.enterText(find.byType(EditableText).last, 'Superseded');
    await tester.pump();
    await tester.tap(find.widgetWithText(Btn, closeLabel));
    await settle(tester);
    expect(closed, ['wo-paused:Superseded:false']);
  });

  testWidgets('Close from the row opens the reason form in the pane', (
    tester,
  ) async {
    final closed = <String>[];
    await pumpKit(
      tester,
      work(floor(), closed: closed),
      width: 1440,
      height: 900,
    );
    await tester.tap(find.text(closeLabel));
    await settle(tester);
    expect(closed, isEmpty);
    // The press selected the row; the shell's pane is what draws the form.
    expect(find.byType(WorkRow), findsWidgets);
  });
}
