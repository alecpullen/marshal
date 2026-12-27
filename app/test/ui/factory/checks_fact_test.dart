import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/work_item_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

/// The Checks fact is true: green only when every check passed, red when one
/// failed, plain otherwise (work-one-list N10).
void main() {
  WorkItemCheck check(String name, WorkItemCheckState state) =>
      WorkItemCheck(name, state);

  test('checks still running are not green', () {
    final fact = checksFactOf([
      check('build', WorkItemCheckState.passed),
      check('test', WorkItemCheckState.running),
      check('lint', WorkItemCheckState.pending),
      check('vet', WorkItemCheckState.passed),
    ]);
    expect(fact.words, '2 of 4 passed, 2 running');
    expect(fact.tone, isNot(Status.ready));
  });

  test('one failed check makes the fact red', () {
    final fact = checksFactOf([
      check('build', WorkItemCheckState.passed),
      check('test', WorkItemCheckState.failed),
    ]);
    expect(fact.words, '1 of 2 passed');
    expect(fact.tone, Status.failed);
  });

  test('all passed is green and says no more', () {
    final fact = checksFactOf([
      check('build', WorkItemCheckState.passed),
      check('test', WorkItemCheckState.passed),
    ]);
    expect(fact.words, '2 of 2 passed');
    expect(fact.tone, Status.ready);
  });
}
