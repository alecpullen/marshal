import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart' show BridgeFailure;
import 'package:marshal_app/src/model/inbox_model.dart';
import 'package:marshal_app/src/model/stack_merge.dart';
import 'package:marshal_app/src/model/work_item_model.dart';

import 'support.dart';

const _a = 'aaaaaaaaa0b1c2d3e4f5061728394a5b';
const _b = 'bbbbbbbbb0b1c2d3e4f5061728394a5b';
const _c = 'ccccccccc0b1c2d3e4f5061728394a5b';

FactoryStack _stackOn(List<String> needs, {Set<String> merged = const {}}) =>
    FactoryStack.fromJson({
      'baseBranch': 'marshal/factory/${needs.first.substring(0, 8)}',
      'kind': 'need',
      'state': 'stacked',
      'needs': [
        for (final id in needs)
          {'itemId': id, 'headSha': 'head-$id', 'merged': merged.contains(id)},
      ],
    });

FactoryItem _ready(
  String id, {
  String title = '',
  String state = 'ready',
  List<String> needs = const [],
  String project = '/home/u/alpha',
  String repo = 'repo-1',
  int number = 1,
}) => factoryItem(
  id: id,
  title: title.isEmpty ? id : title,
  state: state,
  project: project,
  repo: repo,
  needs: needs,
  stack: needs.isEmpty ? null : _stackOn(needs),
  prs: [factoryPR(number: number, baseRef: needs.isEmpty ? 'main' : 'branch')],
);

FactoryStackMerge _merge({
  String id = 'stack-1',
  List<FactoryStackMergeItem> items = const [],
  FactoryStackMergeState state =
      FactoryStackMergeState.factoryStackMergeWaiting,
  String? reason,
}) => FactoryStackMerge.fromJson({
  'id': id,
  'by': 'alice',
  'at': '2026-11-17T10:00:00Z',
  'strategy': 'squash',
  'items': [for (final each in items) each.toJson()],
  'revision': 1,
  'state': state.wire,
  'reason': ?reason,
});

FactoryCompletion _completion({
  FactoryStackMerge? stack,
  String status = 'open',
}) => FactoryCompletion.fromJson({
  'status': status,
  if (stack != null) 'stack': stack.toJson(),
});

FactoryItem _stacked(
  String id, {
  required FactoryStackMerge stack,
  FactoryStackMergeState state =
      FactoryStackMergeState.factoryStackMergeWaiting,
  String? reason,
  List<FactoryRound> rounds = const [],
  List<FactoryPR> prs = const [],
}) {
  final own = _merge(
    id: stack.id,
    items: stack.items,
    state: state,
    reason: reason,
  );
  return factoryItem(
    id: id,
    title: id,
    state: 'ready',
    completion: _completion(stack: own),
    rounds: rounds,
    prs: prs,
  );
}

bool _isReady(FactoryItem item) => item.state == 'ready';

void main() {
  group('readyStackOf', () {
    test('a chain of two is ordered from each end', () {
      final a = _ready(_a, title: 'Base', number: 16);
      final b = _ready(_b, title: 'Top', needs: [_a], number: 17);
      final items = [b, a];

      final fromTop = readyStackOf(b, items: items, ready: _isReady);
      expect(fromTop.map((each) => each.id), [_a, _b]);
      final fromBottom = readyStackOf(a, items: items, ready: _isReady);
      expect(fromBottom.map((each) => each.id), [_a, _b]);
    });

    test('a chain of three is ordered from each end', () {
      final a = _ready(_a, title: 'Base');
      final b = _ready(_b, title: 'Middle', needs: [_a]);
      final c = _ready(_c, title: 'Top', needs: [_b]);
      final items = [c, b, a];

      expect(
        readyStackOf(c, items: items, ready: _isReady).map((each) => each.id),
        [_a, _b, _c],
      );
      expect(
        readyStackOf(a, items: items, ready: _isReady).map((each) => each.id),
        [_a, _b, _c],
      );
    });

    test('one that is not ready makes the stack empty', () {
      final a = _ready(_a, state: 'implementing');
      final b = _ready(_b, needs: [_a]);
      expect(readyStackOf(b, items: [a, b], ready: _isReady), isEmpty);
    });

    test('two items built on the same one stand in merge order', () {
      final a = _ready(_a, title: 'Base');
      final b = _ready(_b, title: 'Left', needs: [_a]);
      final c = _ready(_c, title: 'Right', needs: [_a]);
      final items = [b, c, a];

      final stack = readyStackOf(a, items: items, ready: _isReady);
      expect(stack.map((each) => each.id), [_a, _b, _c]);
    });

    test('another repository never joins', () {
      final a = _ready(_a);
      final b = _ready(_b, needs: [_a], repo: 'repo-2');
      expect(readyStackOf(a, items: [a, b], ready: _isReady), isEmpty);
    });

    test('a dependent that is not ready leaves the ready part intact', () {
      final a = _ready(_a);
      final b = _ready(_b, needs: [_a]);
      final c = _ready(_c, needs: [_b]);
      final stack = readyStackOf(
        a,
        items: [a, b, c],
        ready: (each) => each.id != _c && _isReady(each),
      );
      expect(stack.map((each) => each.id), [_a, _b]);
    });
  });

  group('stackProgressOf', () {
    final items = [
      FactoryStackMergeItem(itemID: _a, title: 'Base', number: 16),
      FactoryStackMergeItem(itemID: _b, title: 'Top', number: 17),
    ];
    final shared = _merge(items: items);

    test('a running stack names the first unmerged item and its checks', () {
      final a = _stacked(
        _a,
        stack: shared,
        state: FactoryStackMergeState.factoryStackMergeMerged,
      );
      final checks = [
        for (var i = 0; i < 13; i++)
          factoryCheck(
            name: 'check-$i',
            conclusion: i < 11 ? 'success' : 'pending',
            status: i < 11 ? 'completed' : 'in_progress',
          ),
      ];
      final b = _stacked(
        _b,
        stack: shared,
        rounds: [factoryRound(number: 1, ci: factoryCI(checks: checks))],
      );
      final progress = stackProgressOf(
        b,
        items: [a, b],
        status: (id) => id == _b
            ? FactoryItemStatus(
                itemID: _b,
                retryNeedsRounds: false,
                unpushed: 0,
                unpushedKnown: false,
                observedAt: '',
                waitingOn: 'checks',
                waitingSince: DateTime.utc(1).toIso8601String(),
              )
            : null,
      )!;

      expect(progress.state, StackProgressState.running);
      expect(progress.merged, 1);
      expect(progress.heading, 'Merged 1 of 2');
      expect(progress.line, 'Merged 1 of 2. Waiting for checks on #17.');
      expect(progress.sentence, contains('Waiting for checks on #17'));
      expect(progress.rows.first.line, 'Merged');
      expect(
        progress.rows.last.line,
        'Rebased without changes. 11 of 13 checks passed.',
      );
    });

    test('the line for a rebase names the rebase', () {
      final a = _stacked(
        _a,
        stack: shared,
        state: FactoryStackMergeState.factoryStackMergeMerged,
      );
      final b = _stacked(_b, stack: shared);
      final progress = stackProgressOf(
        b,
        items: [a, b],
        status: (id) => id == _b
            ? FactoryItemStatus(
                itemID: _b,
                retryNeedsRounds: false,
                unpushed: 0,
                unpushedKnown: false,
                observedAt: '',
                waitingOn: 'worker',
                waitingSince: DateTime.utc(1).toIso8601String(),
              )
            : null,
      )!;
      expect(progress.line, 'Merged 1 of 2. Rebasing #17.');
      expect(progress.sentence, 'Rebasing #17. It then merges by itself.');
    });

    test('a stopped stack carries its reason on the row it stopped at', () {
      final a = _stacked(
        _a,
        stack: shared,
        state: FactoryStackMergeState.factoryStackMergeMerged,
      );
      final b = _stacked(
        _b,
        stack: shared,
        state: FactoryStackMergeState.factoryStackMergeStopped,
        reason: 'The rebase met a conflict in filters.dart.',
      );
      final progress = stackProgressOf(b, items: [a, b])!;

      expect(progress.state, StackProgressState.stopped);
      expect(progress.heading, 'The stack stopped after 1 of 2');
      expect(progress.reason, contains('filters.dart'));
      expect(progress.rows.last.line, contains('filters.dart'));
      expect(progress.sentence, contains('#17 is reviewed again'));
    });

    test('a finished stack says both are merged', () {
      final a = _stacked(
        _a,
        stack: shared,
        state: FactoryStackMergeState.factoryStackMergeMerged,
      );
      final b = _stacked(
        _b,
        stack: shared,
        state: FactoryStackMergeState.factoryStackMergeMerged,
      );
      final progress = stackProgressOf(b, items: [a, b])!;
      expect(progress.state, StackProgressState.done);
      expect(progress.heading, 'Both are merged');
      expect(progress.merged, 2);
    });

    test('an item that is gone is not counted as merged', () {
      final b = _stacked(
        _b,
        stack: shared,
        state: FactoryStackMergeState.factoryStackMergeMerged,
      );
      final progress = stackProgressOf(b, items: [b])!;
      expect(progress.merged, 1);
      expect(
        progress.rows.first.state,
        FactoryStackMergeState.factoryStackMergeWaiting,
      );
    });

    test('the next item names its wait from another item\'s page', () {
      final checks = [
        for (var i = 0; i < 13; i++)
          factoryCheck(
            name: 'check-$i',
            conclusion: i < 11 ? 'success' : 'pending',
            status: i < 11 ? 'completed' : 'in_progress',
          ),
      ];
      final a = _stacked(
        _a,
        stack: shared,
        state: FactoryStackMergeState.factoryStackMergeMerged,
      );
      final b = _stacked(
        _b,
        stack: shared,
        rounds: [factoryRound(number: 1, ci: factoryCI(checks: checks))],
      );
      // The merged item's page holds only its own status.
      final progress = stackProgressOf(
        a,
        items: [a, b],
        status: (id) => id == _a
            ? FactoryItemStatus(
                itemID: _a,
                retryNeedsRounds: false,
                unpushed: 0,
                unpushedKnown: false,
                observedAt: '',
                waitingOn: 'none',
                waitingSince: DateTime.utc(1).toIso8601String(),
              )
            : null,
      )!;
      expect(progress.line, 'Merged 1 of 2. Waiting for checks on #17.');
      expect(progress.sentence, contains('Waiting for checks on #17'));
    });

    test('the first item of a running stack is merging, never rebasing', () {
      final a = _stacked(
        _a,
        stack: shared,
        state: FactoryStackMergeState.factoryStackMergeMerging,
      );
      final b = _stacked(_b, stack: shared);
      final progress = stackProgressOf(
        a,
        items: [a, b],
        status: (id) => FactoryItemStatus(
          itemID: id,
          retryNeedsRounds: false,
          unpushed: 0,
          unpushedKnown: false,
          observedAt: '',
          waitingOn: 'worker',
          waitingSince: DateTime.utc(1).toIso8601String(),
        ),
      )!;
      expect(progress.rows.first.line, 'Merging.');
      expect(progress.line, 'Merged 0 of 2. Merging #16.');
      expect(progress.sentence, isNot(contains('Rebasing')));
    });

    test('no checks reported yet is a checks wait, not a rebase', () {
      final a = _stacked(
        _a,
        stack: shared,
        state: FactoryStackMergeState.factoryStackMergeMerged,
      );
      final b = _stacked(_b, stack: shared);
      final progress = stackProgressOf(
        b,
        items: [a, b],
        status: (id) => id == _b
            ? FactoryItemStatus(
                itemID: _b,
                retryNeedsRounds: false,
                unpushed: 0,
                unpushedKnown: false,
                observedAt: '',
                waitingOn: 'checks',
                waitingSince: DateTime.utc(1).toIso8601String(),
              )
            : null,
      )!;
      expect(progress.rows.last.line, 'Waiting for checks.');
      expect(progress.line, 'Merged 1 of 2. Waiting for checks on #17.');
      expect(progress.sentence, contains('Waiting for checks on #17'));
      expect(progress.sentence, isNot(contains('Rebasing')));
    });
  });

  group('completion ask actions', () {
    List<AskAction> actionsOf(FactoryItem item, List<FactoryItem> items) =>
        asksOf(
          'local',
          item,
          items: items,
        ).singleWhere((ask) => ask.kind == AskKind.completion).actions;

    test('an item built on another gets Merge stack as its primary', () {
      final a = _ready(_a, title: 'Base');
      final b = _ready(_b, title: 'Top', needs: [_a]);
      final actions = actionsOf(b, [a, b]);

      expect(actions.first.label, 'Merge stack (2)');
      expect(actions.first.primary, isTrue);
      expect(actions.any((action) => action.label == 'Open Base'), isFalse);
      expect(
        actions.any((action) => action.label == 'Merge and complete'),
        isFalse,
      );
    });

    test('the item at the bottom keeps Merge and complete first', () {
      final a = _ready(_a, title: 'Base');
      final b = _ready(_b, title: 'Top', needs: [_a]);
      final actions = actionsOf(a, [a, b]);

      expect(actions.take(2).map((action) => action.label), [
        'Merge and complete',
        'Merge stack (2)',
      ]);
      expect(actions.first.primary, isTrue);
      expect(actions[1].primary, isFalse);
    });

    test('without a ready stack the card stays as it is', () {
      final a = _ready(_a, title: 'Base', state: 'implementing');
      final b = _ready(_b, title: 'Top', needs: [_a]);
      final actions = actionsOf(b, [a, b]);
      expect(
        actions.any((action) => action.label.startsWith("Merge stack")),
        isFalse,
      );
      expect(actions.any((action) => action.label == 'Open Base'), isTrue);
    });

    test('while a stack is running the ask has no actions', () {
      final items = [
        FactoryStackMergeItem(itemID: _a, title: 'Base', number: 16),
        FactoryStackMergeItem(itemID: _b, title: 'Top', number: 17),
      ];
      final shared = _merge(items: items);
      final a = _stacked(
        _a,
        stack: shared,
        state: FactoryStackMergeState.factoryStackMergeMerged,
      );
      final b = _stacked(_b, stack: shared);
      final ask = asksOf(
        'local',
        b,
        items: [a, b],
      ).singleWhere((ask) => ask.kind == AskKind.completion);
      expect(ask.actions, isEmpty);
    });
  });

  group('StackMergeModel', () {
    FactoryStackPreview preview({
      String? blocked,
      List<FactoryStackPreviewRow> rows = const [],
    }) => FactoryStackPreview(rows: rows, blocked: blocked);

    FactoryStackPreviewRow row(
      String id, {
      List<String>? needs,
      String? blocked,
      int version = 1,
    }) => FactoryStackPreviewRow(
      itemID: id,
      title: id,
      version: version,
      number: id == _a ? 16 : 17,
      headSHA: 'head-$id',
      needs: needs,
      checks: 'passed',
      findings: 0,
      blocked: blocked,
    );

    test('a press carries versions, heads and merge order', () async {
      FactoryStackMergeRequest? sent;
      final model = StackMergeModel(
        itemID: _b,
        preview: (_) async => preview(
          rows: [
            row(_a),
            row(_b, needs: [_a]),
          ],
        ),
        merge: (request) async {
          sent = request;
          return const FactoryStackMergeAnswer(id: 'stack-1', items: []);
        },
      );
      addTearDown(model.dispose);
      await Future<void>.delayed(Duration.zero);

      expect(await model.press(), isTrue);
      expect(sent!.strategy, 'squash');
      expect(sent!.items.map((entry) => entry.itemID), [_a, _b]);
      expect(sent!.items.last.expectedVersion, 1);
      expect(sent!.items.last.headSHA, 'head-$_b');
    });

    test('leaving off and putting back, and one row left', () async {
      FactoryStackMergeRequest? sent;
      final model = StackMergeModel(
        itemID: _b,
        preview: (_) async => preview(
          rows: [
            row(_a),
            row(_b, needs: [_a]),
          ],
        ),
        merge: (request) async {
          sent = request;
          return const FactoryStackMergeAnswer(id: 'stack-1', items: []);
        },
      );
      addTearDown(model.dispose);
      await Future<void>.delayed(Duration.zero);

      expect(
        model.canLeaveOff(_a),
        isFalse,
        reason: 'the second item needs it',
      );
      expect(model.canLeaveOff(_b), isTrue);
      model.toggle(_b);
      expect(model.isOff(_b), isTrue);
      expect(model.kept.map((each) => each.itemID), [_a]);
      expect(model.blocked, isNull);
      expect(await model.press(), isTrue);
      expect(sent!.items.single.itemID, _a);

      model.toggle(_b);
      expect(model.isOff(_b), isFalse);
    });

    test('a blocked row disables the press', () async {
      final model = StackMergeModel(
        itemID: _b,
        preview: (_) async => preview(
          rows: [
            row(_a),
            row(_b, needs: [_a], blocked: 'Its checks failed.'),
          ],
        ),
        merge: (_) async =>
            const FactoryStackMergeAnswer(id: 'stack-1', items: []),
      );
      addTearDown(model.dispose);
      await Future<void>.delayed(Duration.zero);
      expect(model.blocked, 'Its checks failed.');
      expect(await model.press(), isFalse);
    });

    test('leaving off the only blocked row lifts the preview block', () async {
      final model = StackMergeModel(
        itemID: _b,
        preview: (_) async => preview(
          blocked: 'Its checks failed.',
          rows: [
            row(_a),
            row(_b, needs: [_a]),
            row('c', needs: [_b], blocked: 'Its checks failed.'),
          ],
        ),
        merge: (_) async =>
            const FactoryStackMergeAnswer(id: 'stack-1', items: []),
      );
      addTearDown(model.dispose);
      await Future<void>.delayed(Duration.zero);
      expect(model.blocked, 'Its checks failed.');
      expect(model.canLeaveOff('c'), isTrue);
      model.toggle('c');
      expect(model.kept.map((row) => row.itemID), [_a, _b]);
      expect(model.blocked, isNull);
    });

    test('a preview that itself holds one row can still be pressed', () async {
      FactoryStackMergeRequest? sent;
      final model = StackMergeModel(
        itemID: _a,
        preview: (_) async =>
            preview(blocked: 'The stack has only one item.', rows: [row(_a)]),
        merge: (request) async {
          sent = request;
          return const FactoryStackMergeAnswer(id: 'stack-1', items: []);
        },
      );
      addTearDown(model.dispose);
      await Future<void>.delayed(Duration.zero);
      expect(model.kept.map((row) => row.itemID), [_a]);
      expect(model.blocked, isNull);
      expect(await model.press(), isTrue);
      expect(sent!.items.single.itemID, _a);
    });

    test('a 404 says to update Marshal and offers nothing', () async {
      final model = StackMergeModel(
        itemID: _b,
        preview: (_) async => throw BridgeFailure(404, 'not found'),
        merge: (_) async =>
            const FactoryStackMergeAnswer(id: 'stack-1', items: []),
      );
      addTearDown(model.dispose);
      await Future<void>.delayed(Duration.zero);
      expect(model.unavailable, isTrue);
      expect(model.rows, isEmpty);
      expect(model.blocked, noStackMergeRoute);
      expect(await model.press(), isFalse);
    });

    test('a conflict reads the preview again and keeps the change', () async {
      var reads = 0;
      final model = StackMergeModel(
        itemID: _b,
        preview: (_) async {
          reads++;
          return preview(
            rows: [
              row(_a),
              row(_b, needs: [_a]),
            ],
          );
        },
        merge: (_) async => throw BridgeFailure(
          409,
          'b changed; refresh the stack and try again',
        ),
      );
      addTearDown(model.dispose);
      await Future<void>.delayed(Duration.zero);
      expect(reads, 1);
      expect(await model.press(), isFalse);
      await Future<void>.delayed(Duration.zero);
      expect(reads, 2);
      expect(model.failure, contains('changed'));
      expect(model.sending, isFalse);
    });
  });

  group('checks, unknown and empty stacks', () {
    test('checks reported for an older head do not count', () {
      final items = [
        FactoryStackMergeItem(itemID: _a, title: 'Base', number: 16),
        FactoryStackMergeItem(itemID: _b, title: 'Top', number: 17),
      ];
      final shared = _merge(items: items);
      final a = _stacked(
        _a,
        stack: shared,
        state: FactoryStackMergeState.factoryStackMergeMerged,
      );
      final checks = [
        for (var i = 0; i < 3; i++)
          factoryCheck(
            name: 'check-$i',
            conclusion: 'success',
            status: 'completed',
          ),
      ];
      // The round's head is head-1; its CI belongs to the head it was rebased
      // from, so the bridge would call the new head unchecked.
      final b = _stacked(
        _b,
        stack: shared,
        rounds: [
          factoryRound(
            number: 1,
            ci: factoryCI(headSHA: 'old-head', checks: checks),
          ),
        ],
      );
      final progress = stackProgressOf(
        b,
        items: [a, b],
        status: (id) => id == _b
            ? FactoryItemStatus(
                itemID: _b,
                retryNeedsRounds: false,
                unpushed: 0,
                unpushedKnown: false,
                observedAt: '',
                waitingOn: 'checks',
                waitingSince: DateTime.utc(1).toIso8601String(),
              )
            : null,
      )!;
      expect(progress.rows.last.line, isNot(contains('checks passed')));
      expect(progress.rows.last.line, 'Waiting for checks.');
      expect(progress.line, 'Merged 1 of 2. Waiting for checks on #17.');
    });

    test('an unknown stack state is not reported as finished', () {
      final items = [
        FactoryStackMergeItem(itemID: _a, title: 'Base', number: 16),
        FactoryStackMergeItem(itemID: _b, title: 'Top', number: 17),
      ];
      final shared = _merge(
        items: items,
        state: FactoryStackMergeState.unknown,
      );
      final b = _stacked(
        _b,
        stack: shared,
        state: FactoryStackMergeState.unknown,
      );
      final progress = stackProgressOf(b, items: [b])!;
      expect(progress.state, StackProgressState.running);
      expect(progress.heading, 'Merged 0 of 2');
      expect(progress.line, isNot('Both are merged.'));
    });

    test('a stack naming no items is not reported as finished', () {
      final shared = _merge(items: const []);
      final a = _stacked(_a, stack: shared);
      final progress = stackProgressOf(a, items: [a])!;
      expect(progress.state, StackProgressState.running);
      expect(progress.total, 0);
      expect(progress.line, isNot(contains('All 0 are merged')));
    });
  });
}
