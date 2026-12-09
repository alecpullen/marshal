import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/plan_progress.dart';

import 'support.dart';

FactoryWorkerProgress read({bool known = true, List<int>? done}) =>
    FactoryWorkerProgress(itemID: 'item-1', known: known, tasksDone: done);

void main() {
  const plan =
      '# Plan\n\n## Task 1: Read\nbody\n## Task 2 — Write\n## Task 3\n'
      '    ## Task 9 indented four spaces is code, not a heading\n'
      '### Task 4 is a sub-heading\nA line that says ## Task 5 inline.\n';

  test('counts the task headings, and only headings', () {
    expect(planTaskNumbers(plan), [1, 2, 3]);
    expect(planTaskNumbers('no tasks here'), isEmpty);
    expect(planTaskNumbers(''), isEmpty);
  });

  test('a heading repeated is one task', () {
    expect(planTaskNumbers('## Task 1\n## Task 2\n## Task 1\n'), [1, 2]);
  });

  test('done is the tasks a commit names, among the plan’s own', () {
    final item = factoryItem(plan: plan);

    final progress = planTaskProgressOf(item, read(done: [1, 3, 7]))!;

    // Task 7 is not in the plan, so it is not counted: done never exceeds
    // the total.
    expect(progress.total, 3);
    expect(progress.done, 2);
  });

  test('a plan with tasks and no commits is zero done, not unknown', () {
    final progress = planTaskProgressOf(factoryItem(plan: plan), read())!;

    expect(progress.total, 3);
    expect(progress.done, 0);
  });

  test('when the bridge could not read the commits, done is unknown', () {
    final item = factoryItem(plan: plan);

    for (final unreadable in [null, read(known: false)]) {
      final progress = planTaskProgressOf(item, unreadable)!;
      expect(progress.total, 3);
      expect(progress.done, isNull, reason: 'never a guessed zero');
    }
  });

  test('a plan with no tasks has no plan progress', () {
    expect(
      planTaskProgressOf(factoryItem(plan: 'just prose'), read(done: [1])),
      isNull,
    );
  });

  test('the approved plan, not the draft, is the one counted', () {
    final json = factoryItem(plan: '## Task 1\n').toJson();
    json['approvals'] = [
      {
        'revision': 1,
        'plan': '## Task 1\n## Task 2\n',
        'spec': 's',
        'planHash': 'h',
        'config': (json['draft'] as Map)['config'],
        'implementerSubagents': {'enabled': false, 'concurrency': 0},
        'reviewerSubagents': {'enabled': false, 'concurrency': 0},
        'approvedAt': '2026-11-17T09:05:00Z',
      },
    ];

    final progress = planTaskProgressOf(
      FactoryItem.fromJson(json),
      read(done: [1]),
    )!;

    expect(progress.total, 2);
    expect(progress.done, 1);
  });
}
