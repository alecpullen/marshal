import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/inbox_model.dart';
import 'package:marshal_app/src/model/merge_order.dart';
import 'package:marshal_app/src/model/work_item_model.dart';

import 'support.dart';

/// Two needs' ids as a factory gives them: 32 characters, so the short id
/// names is the first eight.
const _base = '8daf8119a0b1c2d3e4f5061728394a5b';
const _other = 'f945ab00a0b1c2d3e4f5061728394a5b';

/// A stack of [needs], with [merged] already landed, and the base branch the
/// item's delivery pull request was made on.
FactoryStack _stackOn(
  List<String> needs, {
  Set<String> merged = const {},
  String baseBranch = 'marshal/factory/8daf8119',
  String kind = 'need',
  String state = 'stacked',
}) => FactoryStack.fromJson({
  'baseBranch': baseBranch,
  'kind': kind,
  'state': state,
  'needs': [
    for (final id in needs)
      {'itemId': id, 'headSha': 'head-$id', 'merged': merged.contains(id)},
  ],
});

/// A ready item whose delivery pull request merges into [baseRef].
FactoryItem _ready({
  String id = 'item-5',
  String title = 'The dependent',
  String baseRef = 'marshal/factory/8daf8119',
  FactoryStack? stack,
}) => factoryItem(
  id: id,
  title: title,
  state: 'ready',
  stack: stack,
  needs: stack == null
      ? const []
      : [for (final need in stack.needs) need.itemID],
  prs: [factoryPR(baseRef: baseRef)],
);

/// The needs the list holds, in the state the stack recorded: a need that
/// has merged is closed.
List<FactoryItem> _repo({bool baseMerged = false, bool otherMerged = false}) =>
    [
      factoryItem(
        id: _base,
        title: 'The base',
        state: baseMerged ? 'closed' : 'ready',
      ),
      factoryItem(
        id: _other,
        title: 'The other',
        state: otherMerged ? 'closed' : 'ready',
      ),
    ];

void main() {
  test('a ready item stacked on one unmerged need names that merge', () {
    final item = _ready(stack: _stackOn([_base]));
    final order = mergeOrderOf(item, items: _repo());

    expect(order.kind, MergeOrderKind.blocked);
    expect(order.needs.single.id, _base);
    expect(order.needs.single.shortID, '8daf8119');
    expect(order.needs.single.title, 'The base');
    expect(order.names, '\u201cThe base\u201d (8daf8119)');
    // The sentence that disables Merge and complete says what happens by
    // itself, rather than only what cannot be pressed.
    expect(order.mergeNote, contains('moves onto main by itself'));
    expect(order.mergeNote, contains(order.names));
    // The short id, never the raw branch name, is what a person reads.
    expect(order.mergeNote, isNot(contains('marshal/factory/8daf8119')));
  });

  test('a need that has merged is not named as a merge to wait for', () {
    final item = _ready(stack: _stackOn([_base, _other], merged: {_base}));
    final order = mergeOrderOf(item, items: _repo(baseMerged: true));

    expect(order.kind, MergeOrderKind.blocked);
    expect(order.needs.map((need) => need.shortID), ['f945ab00']);
    expect(order.names, '\u201cThe other\u201d (f945ab00)');
  });

  test('a need the list does not hold is named by its short id alone', () {
    final item = _ready(stack: _stackOn([_base]));
    final order = mergeOrderOf(item);

    expect(order.kind, MergeOrderKind.blocked);
    expect(order.needs.single.shortID, '8daf8119');
    expect(order.names, '8daf8119');
  });

  test('the retarget window is waiting for the bridge, not for a merge', () {
    // Every need has merged, so the stack stands on the target branch; the
    // pull request has not been moved onto it yet.
    final item = _ready(
      stack: _stackOn(
        [_base],
        merged: {_base},
        baseBranch: 'main',
        kind: 'target',
      ),
      baseRef: 'marshal/factory/8daf8119',
    );
    final order = mergeOrderOf(item, items: _repo(baseMerged: true));

    expect(order.kind, MergeOrderKind.retargeting);
    expect(order.needs, isEmpty);
    expect(order.targetBranch, 'main');
    expect(order.mergeNote, contains('main'));
  });

  test('an item with no stack merges into the target branch', () {
    final item = _ready(baseRef: 'main');
    final order = mergeOrderOf(item, items: _repo());

    expect(order.kind, MergeOrderKind.none);
    expect(order.names, '');
    expect(order.mergeNote, isNull);
  });

  test('the completion ask says which merge comes first', () {
    final item = _ready(stack: _stackOn([_base]));
    final repo = _repo();
    final ask = asksOf(
      'local',
      item,
      items: repo,
    ).singleWhere((ask) => ask.kind == AskKind.completion);

    expect(
      ask.title,
      'The work is ready and merges after \u201cThe base\u201d (8daf8119)',
    );
    expect(ask.body, contains('moves onto main by itself'));
    // The need is one action away, and it is the card's one primary. It names
    // the item it opens, so a list that draws the same action (the Inbox)
    // opens the need rather than the ask's own item (factory reliability 10).
    expect(
      ask.actions.first,
      const AskAction(
        'Open 8daf8119',
        primary: true,
        kind: AskActionKind.open,
        opens: '8daf8119a0b1c2d3e4f5061728394a5b',
        note: 'Opens the work item whose merge comes first',
      ),
    );
    // Completing without merging would leave the work unlanded, so it is
    // offered and is not the primary.
    final complete = ask.actions.singleWhere(
      (action) => action.label == completeLabel,
    );
    expect(complete.primary, isFalse);
    // The merge the bridge would refuse is drawn disabled, with the sentence
    // saying what brings it.
    final merge = ask.actions.singleWhere(
      (action) => action.label == 'Merge and complete',
    );
    expect(merge.primary, isFalse);
    expect(merge.note, contains('moves onto main by itself'));
    expect(
      WorkItemView.of('local', item, items: repo).mergeOrder.blocked,
      isTrue,
    );
  });

  test('the retarget window says the pull request is moving', () {
    final item = _ready(
      stack: _stackOn(
        [_base],
        merged: {_base},
        baseBranch: 'main',
        kind: 'target',
      ),
      baseRef: 'marshal/factory/8daf8119',
    );
    final ask = asksOf(
      'local',
      item,
      items: _repo(baseMerged: true),
    ).singleWhere((ask) => ask.kind == AskKind.completion);

    expect(ask.title, 'The pull request is moving onto main');
    expect(ask.body, contains('main'));
    final merge = ask.actions.singleWhere(
      (action) => action.label == 'Merge and complete',
    );
    expect(merge.note, contains('main'));
    expect(merge.primary, isFalse);
  });

  test('a need says which items wait on its merge', () {
    final need = factoryItem(
      id: _base,
      title: 'The base',
      state: 'ready',
      prs: [factoryPR(baseRef: 'main')],
    );
    final dependent = _ready(stack: _stackOn([_base]));
    final ask = asksOf(
      'local',
      need,
      items: [need, dependent],
    ).singleWhere((ask) => ask.kind == AskKind.completion);

    expect(ask.body, contains('\u201cThe dependent\u201d (item-5)'));
    expect(ask.body, contains('unblocks'));
    // Nothing waits on an item nothing is stacked on.
    final alone = asksOf(
      'local',
      need,
    ).singleWhere((ask) => ask.kind == AskKind.completion);
    expect(alone.body, isNot(contains('unblocks')));
  });
}
