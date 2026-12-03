import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/host.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/overview_model.dart';
import 'package:marshal_app/src/ui/floor/floor_screen.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/kit.dart';

void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  FloorModel sampleFloor() {
    final planItem = factoryItem(
      id: 'wo-plan',
      title: 'Draft intake workflow',
      state: 'queued',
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
        factoryWorker(
          agentId: 'ag-rev',
          sessionId: 's-rev',
          role: 'reviewer',
        ),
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
    );
  }

  testWidgets(
    'renders all 4 pipeline bays, DAG canvas, worker rack and inspector',
    (tester) async {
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
      expect(find.text('REVIEW'), findsOneWidget);
      expect(find.text('READY'), findsOneWidget);

      expect(find.byType(OrderCard), findsNWidgets(4));
      expect(find.byType(DagCanvas), findsOneWidget);
      expect(find.byType(WorkerRack), findsOneWidget);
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

  testWidgets('tapping DAG node fires onSelectNode and opens Sheet at 800px', (
    tester,
  ) async {
    final floor = sampleFloor();
    String? selectedNode;

    await pumpKit(
      tester,
      FloorScreen(
        model: floor,
        now: now,
        onSelectNode: (id) => selectedNode = id,
        onAttachTui: (_) {},
      ),
      width: 800,
      height: 900,
    );

    await tester.tap(find.text('#101'));
    await tester.pump();

    expect(selectedNode, 'pr-101');
    expect(find.byType(Sheet), findsOneWidget);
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
    });
  }
}
