import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/dag_model.dart' show FloorDag;
import 'package:marshal_app/src/model/factory_priority.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/work_item_model.dart';
import 'package:marshal_app/src/model/work_item_outline.dart';

import 'support.dart';

FloorOrderSummary _order(
  FactoryItem item, {
  PriorityInfo priority = const PriorityInfo.normal(),
}) => FloorOrderSummary(
  host: 'local',
  item: item,
  code: '',
  projectName: 'alpha',
  stage: Stage.implement,
  status: statusOfItem(item),
  doneSteps: 0,
  totalSteps: 0,
  progressLabel: '',
  summaryLabel: '',
  summaryStatus: statusOfItem(item),
  dag: const FloorDag(nodes: [], edges: [], defaultSelectedId: null),
  priority: priority,
);

FactoryEffect _turnEffect(
  String kind, {
  required String model,
  String? thinking,
  String reason = '',
}) => FactoryEffect.fromJson({
  ...factoryEffect(kind, poolModel: model, poolReason: reason).toJson(),
  'poolRoute': {'model': model, if (thinking != null) 'thinking': thinking},
});

FactoryApproval _approval({
  Object? implementerRouting,
  Object? reviewerRouting,
  String? implementerPool,
  String? reviewerPool,
  String plan = '## Task 1\nRead the item.\n## Task 2\nApprove it.\n',
  int maxRounds = 3,
}) {
  final base = factoryApproval().toJson();
  return FactoryApproval.fromJson({
    ...base,
    'plan': plan,
    'config': {
      ...(base['config'] as Map<String, dynamic>),
      'implementerRouting': implementerRouting,
      'reviewerRouting': reviewerRouting,
      if (implementerPool != null) 'implementerPool': implementerPool,
      if (reviewerPool != null) 'reviewerPool': reviewerPool,
      'maxRounds': maxRounds,
    },
  });
}

FactoryItemOverview _overview({
  String? goal,
  List<Map<String, Object?>> steps = const [],
  List<Map<String, Object?>> rounds = const [],
}) => FactoryItemOverview.fromJson({
  'itemId': 'item-1',
  'goal': ?goal,
  'now': {
    'kind': 'working',
    'title': 'Building',
    'since': '2026-11-17T09:00:00Z',
  },
  'steps': steps,
  'rounds': rounds,
  'workers': <Object?>[],
});

Map<String, Object?> _step(int number, String title, String state) => {
  'number': number,
  'title': title,
  'state': state,
};

Map<String, Object?> _roundJson(
  int number, {
  String endedAt = '2026-11-17T09:20:00Z',
  String? line,
}) => {
  'number': number,
  'startedAt': '2026-11-17T09:00:00Z',
  'endedAt': endedAt,
  'buildSeconds': 60,
  'checksSeconds': 10,
  'reviewSeconds': 30,
  'personSeconds': 0,
  'line': ?line,
};

void main() {
  test("a turn's own route names the model, the provider and the effort", () {
    final item = factoryItem(
      effects: [
        _turnEffect(
          'implement',
          model: 'openscale.so/deepseek-v4.1-flash',
          thinking: 'low',
        ),
        _turnEffect(
          'review',
          model: 'opencode-go/deepseek-v4.1-flash',
          thinking: 'high',
        ),
      ],
    );
    final makers = workItemMakersOf(item);
    expect(makers.builder.value, 'deepseek-v4.1-flash');
    expect(makers.builder.detail, 'Openscale · low effort');
    expect(makers.reviewer.value, 'deepseek-v4.1-flash');
    expect(makers.reviewer.detail, 'Opencode Go · high effort');
  });

  test('a turn with no thinking level says default effort', () {
    final item = factoryItem(
      effects: [
        _turnEffect('implement', model: 'openscale.so/deepseek-v4.1-flash'),
      ],
    );
    final makers = workItemMakersOf(item);
    expect(makers.builder.value, 'deepseek-v4.1-flash');
    expect(makers.builder.detail, 'Openscale · default effort');
  });

  test('before a turn, an approved pool is named as a pool', () {
    final item = factoryItem(
      approvals: [
        _approval(implementerPool: 'by-priority', reviewerPool: 'reviews'),
      ],
    );
    final makers = workItemMakersOf(item);
    expect(makers.builder.value, 'by-priority pool');
    expect(makers.builder.detail, isEmpty);
    expect(makers.reviewer.value, 'reviews pool');
    expect(makers.reviewer.detail, isEmpty);
  });

  test('an external agent is named by its label', () {
    final item = factoryItem(
      approvals: [
        _approval(
          implementerRouting: {
            'agent': 'claude',
            'options': {'model': 'haiku', 'effort': 'low'},
          },
        ),
      ],
    );
    final makers = workItemMakersOf(item);
    expect(makers.builder.value, 'claude (haiku, low)');
    expect(makers.builder.detail, isEmpty);
  });

  test('with no choice recorded, it is the project’s default', () {
    final makers = workItemMakersOf(factoryItem());
    expect(makers.builder.value, "The project's default");
    expect(makers.reviewer.value, "The project's default");
    expect(makers.builder.detail, isEmpty);
    expect(makers.reviewer.detail, isEmpty);
  });

  test('the plan counts done steps and names the one under way', () {
    final overview = _overview(
      steps: [
        _step(1, 'Read the event', 'done'),
        _step(2, 'Shape the row', 'done'),
        _step(3, 'Each page uses its shape', 'doing'),
        _step(4, 'Write the test', 'pending'),
      ],
    );
    final outline = workItemOutlineOf(
      _order(factoryItem()),
      now: 'Implementing · 12m',
      overview: overview,
    );
    final plan = outline.facts.singleWhere((fact) => fact.label == 'Plan');
    expect(plan.value, '2 of 4 steps done');
    expect(plan.note, 'Now: Each page uses its shape');
  });

  test('without an overview the plan says only how many steps', () {
    final item = factoryItem(
      plan:
          '## Task 1\nOne.\n## Task 2\nTwo.\n## Task 3\nThree.\n'
          '## Task 4\nFour.\n',
    );
    final outline = workItemOutlineOf(_order(item), now: 'Implementing · 12m');
    final plan = outline.facts.singleWhere((fact) => fact.label == 'Plan');
    expect(plan.value, '4 steps');
    expect(plan.note, isEmpty);
  });

  test('the last finished round’s result is the rounds note, and a running '
      'round is not', () {
    final item = factoryItem(
      rounds: [
        factoryRound(number: 1, causes: const ['first']),
      ],
      approvals: [_approval()],
      state: 'implementing',
      stage: 'implement',
    );
    final overview = _overview(
      rounds: [
        _roundJson(2, endedAt: '0001-01-01T00:00:00Z', line: 'Still running.'),
        _roundJson(
          1,
          line: 'Sent back: 4 faults. The first: a question could be lost.',
        ),
      ],
    );
    final outline = workItemOutlineOf(
      _order(item),
      now: 'Implementing · 12m',
      overview: overview,
    );
    final rounds = outline.facts.singleWhere((fact) => fact.label == 'Rounds');
    expect(rounds.value, 'Repair 1 of 3');
    expect(rounds.note, 'Round 1: Sent back: 4 faults.');
  });

  test('a failed check marks the pull request fact', () {
    final item = factoryItem(
      prs: [factoryPR(number: 857, draft: true)],
      rounds: [
        factoryRound(
          ci: factoryCI(
            checks: [
              factoryCheck(name: 'build', conclusion: 'failure'),
              factoryCheck(name: 'test'),
            ],
          ),
        ),
      ],
    );
    final outline = workItemOutlineOf(_order(item), now: 'Checks · 3m');
    final pr = outline.facts.singleWhere(
      (fact) => fact.label == 'Pull request',
    );
    expect(pr.value, '#857 draft');
    expect(pr.note, '1 of 2 checks passed · 1 failed');
    expect(pr.failed, isTrue);
    expect(pr.passed, isFalse);
  });

  test('normal priority, no blocked items and one host add no lines', () {
    final outline = workItemOutlineOf(
      _order(factoryItem()),
      now: 'Implementing · 12m',
    );
    expect(
      outline.facts.map((fact) => fact.label),
      isNot(
        anyOf(contains('Priority'), contains('Holds up'), contains('Runs on')),
      ),
    );
  });

  test('a leading Goal label is not repeated', () {
    final item = factoryItem(
      plan:
          '# The plan\n\n'
          '**Goal:** Ship the *outline* and the `quick` view.\n\n'
          '## Task 1\nDo it.\n',
    );
    final outline = workItemOutlineOf(_order(item), now: 'Implementing · 12m');
    expect(outline.goal, 'Ship the outline and the quick view.');
  });
}
