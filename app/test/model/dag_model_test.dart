import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/dag_model.dart';
import 'package:marshal_app/src/model/thread_ref.dart';

import 'support.dart';

FactoryPR _stackedPr({
  required int number,
  required String headRef,
  required String baseRef,
  String headSHA = 'abc123456',
  String state = 'open',
  bool draft = false,
}) => FactoryPR(
  number: number,
  url: 'https://forge.test/o/r/pull/$number',
  nodeID: 'node-$number',
  headRef: headRef,
  baseRef: baseRef,
  headSHA: headSHA,
  baseSHA: 'base-1',
  state: state,
  draft: draft,
);

void main() {
  test('single-PR item in implementing maps stages, binds worker/PR, and selects implement', () {
    final item = factoryItem(
      state: 'implementing',
      workers: [
        factoryWorker(
          agentId: 'agent-plan',
          sessionId: 'sess-plan',
          role: 'planner',
          parked: true,
        ),
        factoryWorker(
          agentId: 'agent-impl',
          sessionId: 'sess-impl',
          role: 'implementer',
          parked: false,
        ),
      ],
      prs: [factoryPR(number: 412, headSHA: 'deadbeef1234')],
    );

    final dag = buildItemDag(item);
    expect(dag.nodes.map((n) => n.id), [
      'plan',
      'implement',
      'checks',
      'review',
      'ready',
    ]);
    expect(dag.nodes.every((n) => n.kind == FloorNodeKind.stage), isTrue);
    expect(dag.nodes[0].status, ThreadStatus.ready);
    expect(dag.nodes[1].status, ThreadStatus.running);
    expect(dag.nodes[2].status, ThreadStatus.idle);
    expect(dag.nodes[3].status, ThreadStatus.idle);
    expect(dag.nodes[4].status, ThreadStatus.idle);

    expect(dag.nodes[0].agentId, 'agent-plan');
    expect(dag.nodes[1].agentId, 'agent-impl');
    expect(dag.nodes[1].sessionId, 'sess-impl');
    expect(dag.nodes[1].workerLabel, 'The implementer');
    expect(dag.nodes[1].pullNumber, 412);
    expect(dag.nodes[1].pullUrl, 'https://forge.test/o/r/pull/412');
    expect(dag.nodes[1].metricLabel, contains('#412'));
    expect(dag.nodes[1].metricLabel, contains('deadbee'));

    expect(dag.edges.length, 4);
    expect(dag.edges[0].from, 'plan');
    expect(dag.edges[0].to, 'implement');
    expect(dag.edges[0].status, ThreadStatus.running);
    expect(dag.defaultSelectedId, 'implement');
  });

  test('item with pending FactoryDecision marks hasPendingDecision and selects that node', () {
    final decision = FactoryDecision(
      id: 'dec-1',
      kind: 'question',
      question: 'Keep legacy flag?',
      reason: 'Two callers still reference it',
      effectID: 'eff-1',
      createdAt: '2026-11-17T09:40:00Z',
    );
    final item = factoryItem(
      state: 'needs_input',
      stage: 'review',
      decision: decision,
    );

    final dag = buildItemDag(item);
    final reviewNode = dag.nodes.firstWhere((n) => n.id == 'review');
    expect(reviewNode.status, ThreadStatus.needsYou);
    expect(reviewNode.hasPendingDecision, isTrue);
    expect(reviewNode.detail, 'Keep legacy flag?');
    expect(dag.nodes.where((n) => n.hasPendingDecision).map((n) => n.id), [
      'review',
    ]);
    expect(dag.defaultSelectedId, 'review');
  });

  test('the strip draws checks as running while the reviewer reads the head', () {
    final item = factoryItem(
      state: 'reviewing',
      rounds: [
        factoryRound(
          number: 1,
          ci: factoryCI(
            checks: [
              factoryCheck(
                name: 'build',
                status: 'in_progress',
                conclusion: '',
              ),
            ],
          ),
        ),
      ],
    );
    final dag = buildItemDag(item);
    expect(
      dag.nodes.firstWhere((n) => n.id == 'checks').status,
      ThreadStatus.running,
      reason: 'the checks of the reviewed head are still running',
    );
    expect(
      dag.nodes.firstWhere((n) => n.id == 'review').status,
      ThreadStatus.running,
    );

    // Once every check of the head has finished, the strip draws them as done.
    final finished = factoryItem(
      state: 'reviewing',
      rounds: [
        factoryRound(number: 1, ci: factoryCI(checks: [factoryCheck()])),
      ],
    );
    expect(
      buildItemDag(finished).nodes.firstWhere((n) => n.id == 'checks').status,
      ThreadStatus.ready,
    );
  });

  test('multi-PR stacked item lays out parent at layer 0 and parallel children at layer 1', () {
    final pr1 = _stackedPr(
      number: 101,
      headRef: 'feat/base',
      baseRef: 'main',
      headSHA: 'sha-101',
      state: 'merged',
    );
    final pr2 = _stackedPr(
      number: 102,
      headRef: 'feat/part-a',
      baseRef: 'feat/base',
      headSHA: 'sha-102',
      state: 'open',
    );
    final pr3 = _stackedPr(
      number: 103,
      headRef: 'feat/part-b',
      baseRef: 'feat/base',
      headSHA: 'sha-103',
      state: 'open',
    );

    final failingCi = FactoryCI(
      headSHA: 'sha-103',
      checks: [
        FactoryCheck(
          key: const FactoryCheckKey(kind: 'check_run', name: 'unit', appID: 1),
          id: 'c-1',
          sha: 'sha-103',
          status: 'completed',
          conclusion: 'failure',
          url: '',
          logTail: '',
          observedAt: '2026-11-17T09:10:00Z',
        ),
      ],
      complete: true,
      observedAt: '2026-11-17T09:10:00Z',
    );

    final item = factoryItem(
      state: 'implementing',
      prs: [pr1, pr2, pr3],
      rounds: [factoryRound(number: 1, ci: failingCi)],
      workers: [factoryWorker(agentId: 'agent-impl', sessionId: 'sess-impl')],
    );

    final dag = buildItemDag(item);
    expect(dag.nodes.length, 3);
    expect(dag.nodes.every((n) => n.kind == FloorNodeKind.pullRequest), isTrue);

    final n1 = dag.nodes.firstWhere((n) => n.id == 'pr-101');
    final n2 = dag.nodes.firstWhere((n) => n.id == 'pr-102');
    final n3 = dag.nodes.firstWhere((n) => n.id == 'pr-103');

    expect(n1.layer, 0);
    expect(n1.index, 0);
    expect(n1.status, ThreadStatus.ready);
    expect(n1.agentId, isNull);

    expect(n2.layer, 1);
    expect(n2.index, 0);
    expect(n2.agentId, 'agent-impl');

    expect(n3.layer, 1);
    expect(n3.index, 1);
    expect(n3.status, ThreadStatus.failed);

    expect(dag.edges.map((e) => '${e.from}->${e.to}'), [
      'pr-101->pr-102',
      'pr-101->pr-103',
    ]);
    expect(dag.defaultSelectedId, 'pr-103');
  });

  test('multi-PR item without matching refs chains in bridge order', () {
    final pr1 = _stackedPr(number: 1, headRef: 'branch-a', baseRef: 'main');
    final pr2 = _stackedPr(number: 2, headRef: 'branch-b', baseRef: 'main');
    final item = factoryItem(prs: [pr1, pr2]);

    final dag = buildItemDag(item);
    expect(dag.edges.map((e) => '${e.from}->${e.to}'), ['pr-1->pr-2']);
    expect(dag.nodes[0].layer, 0);
    expect(dag.nodes[1].layer, 1);
  });

  test(
    'cycle in baseRef/headRef terminates cleanly without infinite recursion',
    () {
      final pr1 = _stackedPr(
        number: 1,
        headRef: 'branch-a',
        baseRef: 'branch-b',
      );
      final pr2 = _stackedPr(
        number: 2,
        headRef: 'branch-b',
        baseRef: 'branch-a',
      );
      final item = factoryItem(prs: [pr1, pr2]);

      final dag = buildItemDag(item);
      expect(dag.nodes.length, 2);
      expect(dag.edges.length, 2);
      for (final node in dag.nodes) {
        expect(node.layer, greaterThanOrEqualTo(0));
        expect(node.index, greaterThanOrEqualTo(0));
      }
    },
  );
}
