import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/host.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/overview_model.dart';
import 'package:marshal_app/src/model/work_item_model.dart';

import 'support.dart';

HostCapacity _host(String name) => HostCapacity(
  host: name,
  reach: HostReach.live,
  lastContact: DateTime.utc(2026, 11, 17, 10),
  threads: 1,
  needsYou: 0,
);

void main() {
  test('excludes historical items and always populates all 4 Stage keys', () {
    final model = buildFloorModel(
      items: [
        (host: 'local', item: factoryItem(id: 'closed-1', state: 'closed')),
        (host: 'local', item: factoryItem(id: 'stopped-1', state: 'stopped')),
      ],
      independentAgents: const [],
      hosts: [_host('local')],
      needsYouCount: 0,
      readyPullCount: 0,
    );

    expect(model.allOrders, isEmpty);
    expect(model.byStage.keys.toSet(), Stage.values.toSet());
    for (final stage in Stage.values) {
      expect(model.byStage[stage], isEmpty);
    }
    expect(model.selectedOrder, isNull);
    expect(model.selectedNode, isNull);
  });

  test('project filtering narrows byStage and allOrders while listing all projects', () {
    final alphaDraft = factoryItem(
      id: 'alpha-1',
      state: 'draft',
      project: '/home/u/alpha',
    );
    final betaImpl = factoryItem(
      id: 'beta-1',
      state: 'implementing',
      project: '/home/u/beta',
      prs: [factoryPR(number: 77)],
    );
    final betaRepair = factoryItem(
      id: 'beta-2',
      state: 'repairing',
      project: '/home/u/beta',
      rounds: [factoryRound(number: 1), factoryRound(number: 2)],
    );

    final model = buildFloorModel(
      items: [
        (host: 'local', item: betaImpl),
        (host: 'local', item: alphaDraft),
        (host: 'local', item: betaRepair),
      ],
      independentAgents: const [],
      hosts: [_host('local')],
      needsYouCount: 1,
      readyPullCount: 0,
      projectFilter: 'beta',
    );

    expect(model.projects, ['alpha', 'beta']);
    expect(model.projectFilter, 'beta');
    expect(model.allOrders.map((o) => o.item.id), ['beta-1', 'beta-2']);
    expect(model.byStage[Stage.plan], isEmpty);
    expect(model.byStage[Stage.implement]!.length, 2);

    final implOrder = model.allOrders.firstWhere((o) => o.item.id == 'beta-1');
    expect(implOrder.code, 'BETA-1');
    expect(implOrder.projectName, 'beta');
    expect(implOrder.doneSteps, 1);
    expect(implOrder.totalSteps, 4);
    expect(implOrder.progressLabel, '1 PR');
    expect(implOrder.summaryLabel, 'Implementing');

    final repairOrder = model.allOrders.firstWhere(
      (o) => o.item.id == 'beta-2',
    );
    expect(repairOrder.progressLabel, 'Round 2');
    expect(repairOrder.summaryLabel, 'Repair 2/3');
  });

  test('selection keeps matching item/node and falls back gracefully when absent', () {
    final decision = FactoryDecision(
      id: 'dec-1',
      kind: 'question',
      question: 'Ship with warning?',
      reason: 'One optional check skipped',
      effectID: 'eff-1',
      createdAt: '2026-11-17T09:40:00Z',
    );
    final needsYouItem = factoryItem(
      id: 'item-ask',
      state: 'needs_input',
      stage: 'review',
      decision: decision,
      updatedAt: DateTime.utc(2026, 11, 17, 9),
    );
    final runningOlder = factoryItem(
      id: 'item-old',
      state: 'implementing',
      updatedAt: DateTime.utc(2026, 11, 17, 8),
    );
    final runningNewer = factoryItem(
      id: 'item-new',
      state: 'implementing',
      updatedAt: DateTime.utc(2026, 11, 17, 11),
    );

    // Explicit valid selection is preserved.
    final explicit = buildFloorModel(
      items: [
        (host: 'local', item: runningOlder),
        (host: 'local', item: needsYouItem),
        (host: 'local', item: runningNewer),
      ],
      independentAgents: const [],
      hosts: [_host('local')],
      needsYouCount: 1,
      readyPullCount: 0,
      selectedItemId: 'item-new',
      selectedNodeId: 'plan',
    );
    expect(explicit.selectedOrder?.item.id, 'item-new');
    expect(explicit.selectedNode?.id, 'plan');
    expect(explicit.byStage[Stage.implement]!.map((o) => o.item.id), [
      'item-new',
      'item-old',
    ]);

    // Disappeared item & node fall back to needsYou order and its default node.
    final fallback = buildFloorModel(
      items: [
        (host: 'local', item: runningOlder),
        (host: 'local', item: needsYouItem),
        (host: 'local', item: runningNewer),
      ],
      independentAgents: const [],
      hosts: [_host('local')],
      needsYouCount: 1,
      readyPullCount: 0,
      selectedItemId: 'deleted-item',
      selectedNodeId: 'deleted-node',
    );
    expect(fallback.selectedOrder?.item.id, 'item-ask');
    expect(fallback.selectedOrder?.summaryLabel, 'Ship with warning?');
    expect(fallback.selectedNode?.id, 'review');
  });
}
