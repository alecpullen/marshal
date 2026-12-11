import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/overview_model.dart';
import 'package:marshal_app/src/model/work_item_model.dart';
import 'package:marshal_app/src/ui/floor/floor_inspector.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

import '../../model/support.dart';
import '../../support/kit.dart';

void main() {
  final now = DateTime.utc(2026, 11, 17, 12);

  FloorModel makeFloor({FactoryDecision? decision}) {
    final item = factoryItem(
      id: 'wo-12ab',
      title: 'Implement factory floor inspector',
      state: 'implementing',
      repo: 'acme/marshal',
      workers: [
        factoryWorker(
          agentId: 'ag-42',
          sessionId: 'sess-42',
          role: 'implementer',
        ),
      ],
      decision: decision,
      rounds: [
        factoryRound(
          ci: factoryCI(checks: [factoryCheck(name: 'flutter_test')]),
        ),
      ],
    );
    return buildFloorModel(
      items: [(host: 'studio-box', item: item)],
      independentAgents: const [],
      hosts: const <HostCapacity>[],
      needsYouCount: decision != null ? 1 : 0,
      readyPullCount: 0,
      selectedItemId: item.id,
      selectedNodeId: 'implement',
    );
  }

  testWidgets('the header names the order and the attach command copies', (
    tester,
  ) async {
    final floor = makeFloor();
    final order = floor.selectedOrder!;
    final node = floor.selectedNode!;
    String? emitted;

    await pumpKit(
      tester,
      SizedBox(
        width: Layout.inspectorFloor,
        height: 700,
        child: FloorInspector(
          order: order,
          node: node,
          now: now,
          itemView: WorkItemView.of(order.host, order.item),
          onAttachTui: (cmd) => emitted = cmd,
          onOpenTranscript: () {},
        ),
      ),
      width: 500,
      height: 800,
    );

    expect(find.text('${order.code} · ${order.projectName}'), findsOneWidget);
    expect(find.text(order.item.title.trim()), findsOneWidget);
    expect(find.text('${order.code} · ${node.badge}'), findsNothing);
    expect(find.text('studio-box'), findsOneWidget);
    expect(find.text('factory/wo-12ab'), findsOneWidget);
    expect(find.text('acme/marshal'), findsOneWidget);

    await tester.tap(find.byType(TuiAttachBtn).first);
    await tester.pump();
    expect(emitted, 'marshal attach ag-42 --host studio-box');
  });

  testWidgets("a stage strip marks the order's stage", (tester) async {
    final floor = makeFloor();
    final order = floor.selectedOrder!;

    await pumpKit(
      tester,
      SizedBox(
        width: Layout.inspectorFloor,
        height: 700,
        child: FloorInspector(
          order: order,
          node: floor.selectedNode!,
          now: now,
          itemView: WorkItemView.of(order.host, order.item),
        ),
      ),
      width: 500,
      height: 800,
    );

    final strip = tester.widget<StageStrip>(find.byType(StageStrip));
    expect(strip.current, Stage.implement.index);
  });

  testWidgets('the stage card names its stage', (tester) async {
    final floor = makeFloor();
    final order = floor.selectedOrder!;
    final node = floor.selectedNode!;

    await pumpKit(
      tester,
      SizedBox(
        width: Layout.inspectorFloor,
        height: 700,
        child: FloorInspector(
          order: order,
          node: node,
          now: now,
          itemView: WorkItemView.of(order.host, order.item),
        ),
      ),
      width: 500,
      height: 800,
    );

    expect(find.text('Implement · Running'), findsOneWidget);
  });

  testWidgets('a ready order whose merge failed says why in the inspector', (
    tester,
  ) async {
    final item = factoryItem(
      id: 'wo-12ab',
      state: 'ready',
      repo: 'acme/marshal',
      completion: FactoryCompletion.fromJson({
        'status': 'open',
        'links': [],
        'records': [],
        'batch': {
          'id': 'batch-1',
          'requestId': 'req-1',
          'state': 'stopped',
          'completeAfter': true,
          'steps': [
            {
              'repoId': 'acme/marshal',
              'number': 271,
              'nodeId': 'node-271',
              'headSha': 'head',
              'baseRef': 'main',
              'strategy': 'squash',
              'state': 'failed',
              'result': 'Pull Request has merge conflicts',
            },
          ],
        },
      }),
    );
    final floor = buildFloorModel(
      items: [(host: 'studio-box', item: item)],
      independentAgents: const [],
      hosts: const <HostCapacity>[],
      needsYouCount: 0,
      readyPullCount: 0,
      selectedItemId: item.id,
      selectedNodeId: 'ready',
    );
    final order = floor.selectedOrder!;
    await pumpKit(
      tester,
      SizedBox(
        width: Layout.inspectorFloor,
        height: 900,
        child: FloorInspector(
          order: order,
          node: floor.selectedNode!,
          now: now,
          itemView: WorkItemView.of(order.host, order.item),
        ),
      ),
      width: 500,
      height: 1000,
    );

    expect(find.text(mergeFailedAskTitle), findsOneWidget);
    expect(
      find.textContaining('Pull Request has merge conflicts'),
      findsWidgets,
    );
  });

  testWidgets('renders ItemAsks when itemView has a pending decision', (
    tester,
  ) async {
    final decision = FactoryDecision.fromJson({
      'id': 'dec-1',
      'kind': 'question',
      'question': 'Should the drawer dock by default?',
      'reason': 'Need confirmation before merging.',
      'effectId': 'effect-implementer',
      'createdAt': '2026-11-17T11:30:00Z',
    });
    final floor = makeFloor(decision: decision);
    final order = floor.selectedOrder!;
    final node = floor.selectedNode!;
    String? answered;

    await pumpKit(
      tester,
      SizedBox(
        width: Layout.inspectorFloor,
        height: 700,
        child: FloorInspector(
          order: order,
          node: node,
          now: now,
          itemView: WorkItemView.of(order.host, order.item),
          onAnswer: (answer) async => answered = answer,
        ),
      ),
      width: 500,
      height: 800,
    );

    expect(find.byType(AskCard), findsOneWidget);
    expect(find.text('Should the drawer dock by default?'), findsAtLeast(1));

    await tester.enterText(find.byType(Field).first, 'Yes, dock on wide');
    await tester.pump();
    await tester.tap(find.text('Answer'));
    await tester.pump();
    expect(answered, 'Yes, dock on wide');
  });

  testWidgets('Open transcript invokes callback and steer bar sends & clears', (
    tester,
  ) async {
    final floor = makeFloor();
    final order = floor.selectedOrder!;
    final node = floor.selectedNode!;
    var transcriptOpens = 0;
    String? steered;

    await pumpKit(
      tester,
      SizedBox(
        width: Layout.inspectorFloor,
        height: 700,
        child: FloorInspector(
          order: order,
          node: node,
          now: now,
          itemView: WorkItemView.of(order.host, order.item),
          onOpenTranscript: () => transcriptOpens++,
          onSteerPlanner: (text) async => steered = text,
        ),
      ),
      width: 500,
      height: 800,
    );

    await tester.tap(find.text('Open transcript'));
    await tester.pump();
    expect(transcriptOpens, 1);

    await tester.enterText(find.byType(Field).last, 'Prioritize unit tests');
    await tester.pump();
    await tester.tap(find.text('Send'));
    await tester.pump();
    await tester.pump();

    expect(steered, 'Prioritize unit tests');
    final field = tester.widget<Field>(find.byType(Field).last);
    expect(field.controller?.text, isEmpty);
  });

  testWidgets('steer bar shows friendly inline error when future rejects', (
    tester,
  ) async {
    final floor = makeFloor();
    final order = floor.selectedOrder!;
    final node = floor.selectedNode!;

    await pumpKit(
      tester,
      SizedBox(
        width: Layout.inspectorFloor,
        height: 700,
        child: FloorInspector(
          order: order,
          node: node,
          now: now,
          onSteerPlanner: (_) async =>
              throw const FormatException('raw-json-garbage'),
        ),
      ),
      width: 500,
      height: 800,
    );

    await tester.enterText(find.byType(Field).first, 'Keep going');
    await tester.pump();
    await tester.tap(find.text('Send'));
    await tester.pump();
    await tester.pump();

    expect(find.textContaining('raw-json-garbage'), findsNothing);
    expect(find.textContaining('cannot read'), findsOneWidget);
    expect(find.text('Send'), findsOneWidget);
    // Field keeps the unsent text so the operator can retry.
    final field = tester.widget<Field>(find.byType(Field).first);
    expect(field.controller?.text, 'Keep going');
  });
}
