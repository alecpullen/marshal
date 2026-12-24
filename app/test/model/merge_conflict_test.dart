import 'package:flutter_test/flutter_test.dart' hide matches;
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/model/floor_model.dart';
import 'package:marshal_app/src/model/inbox_model.dart';
import 'package:marshal_app/src/model/overview_model.dart';
import 'package:marshal_app/src/model/thread_ref.dart';
import 'package:marshal_app/src/model/work_item_model.dart';

import 'support.dart';

/// What the bridge journals when the forge refused a merge for conflicts
/// (web/bridge/factory_completion_batch.go).
const _refusal =
    'pull request #271 conflicts with main, so the forge refused the merge '
    '(factory pull request merge was refused: forge API returned 405: Pull '
    'Request has merge conflicts)';

FactoryCompletion _stoppedBatch({String state = 'failed'}) =>
    FactoryCompletion.fromJson({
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
            'repoId': 'repo-1',
            'number': 271,
            'nodeId': 'node-271',
            'headSha': 'head',
            'baseRef': 'main',
            'strategy': 'squash',
            'state': state,
            'result': _refusal,
          },
        ],
      },
    });

void main() {
  _ciWaitTests();
  group('a stopped merge batch', () {
    test('the completion ask says the merge failed and why', () {
      final item = factoryItem(state: 'ready', completion: _stoppedBatch());
      final ask = asksOf('local', item).single;
      expect(ask.kind, AskKind.completion);
      expect(ask.title, mergeFailedAskTitle);
      expect(ask.body, contains('The merge of #271 failed'));
      expect(ask.body, contains('Pull Request has merge conflicts'));
      expect(
        ask.actions.map((action) => action.label),
        contains('Merge and complete'),
        reason: 'the person decides again once it is repaired',
      );
    });

    test('an unknown outcome says it may not have finished', () {
      final item = factoryItem(
        state: 'ready',
        completion: _stoppedBatch(state: 'uncertain'),
      );
      expect(
        asksOf('local', item).single.body,
        contains('may not have finished'),
      );
    });

    test('a ready item with no stopped batch asks as it always did', () {
      final item = factoryItem(state: 'ready');
      final ask = asksOf('local', item).single;
      expect(ask.title, 'The work is ready to finish');
      expect(stoppedMergeOf(item), isNull);
    });

    test('the Floor card and its ready stage carry the reason', () {
      final item = factoryItem(state: 'ready', completion: _stoppedBatch());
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
      expect(order.summaryLabel, 'Merge failed');
      final ready = order.dag.nodes.firstWhere((n) => n.id == 'ready');
      expect(ready.detail, contains('Pull Request has merge conflicts'));
    });
  });

  group('an active and completed merge batch', () {
    FactoryCompletion activeBatch() => FactoryCompletion.fromJson({
      'status': 'open',
      'links': [],
      'records': [],
      'batch': {
        'id': 'batch-1',
        'requestId': 'req-1',
        'state': 'active',
        'completeAfter': true,
        'steps': [
          {
            'repoId': 'repo-1',
            'number': 271,
            'nodeId': 'node-271',
            'headSha': 'head',
            'baseRef': 'main',
            'strategy': 'squash',
            'state': 'dispatched',
          },
        ],
      },
    });

    FactoryCompletion completedBatch() => FactoryCompletion.fromJson({
      'status': 'complete',
      'links': [],
      'records': [],
      'batch': {
        'id': 'batch-1',
        'requestId': 'req-1',
        'state': 'complete',
        'completeAfter': true,
        'steps': [
          {
            'repoId': 'repo-1',
            'number': 271,
            'nodeId': 'node-271',
            'headSha': 'head',
            'baseRef': 'main',
            'strategy': 'squash',
            'state': 'confirmed',
            'result': 'merged',
          },
        ],
      },
    });

    test(
      'an active merge batch reports merging on the ask, view and Floor',
      () {
        final item = factoryItem(
          state: 'ready',
          completion: activeBatch(),
          prs: [factoryPR(number: 271)],
        );
        final active = activeMergeOf(item)!;
        expect(active.numbers, [271]);
        expect(active.words, 'Merging #271 and completing (squash)…');
        // A merge is not work running: the item stays ready until it lands.
        expect(statusOfItem(item), ThreadStatus.ready);

        final ask = asksOf('local', item).single;
        expect(ask.kind, AskKind.completion);
        expect(ask.title, mergeActiveAskTitle);
        expect(ask.body, active.words);

        final view = WorkItemView.of('local', item);
        expect(view.activeMerge, isNotNull);
        expect(view.completionReceipt, isNull);
        expect(view.stageWords, 'Ready for review · Merging');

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
        expect(order.summaryLabel, 'Merging');
        final ready = order.dag.nodes.firstWhere((n) => n.id == 'ready');
        expect(ready.detail, active.words);
      },
    );

    test(
      'a completed merge batch exposes a completion receipt across states',
      () {
        final readyItem = factoryItem(
          state: 'ready',
          completion: completedBatch(),
          prs: [factoryPR(number: 271, state: 'merged')],
        );
        final readyView = WorkItemView.of('local', readyItem);
        expect(readyView.asks, isEmpty);
        expect(readyView.activeMerge, isNull);
        expect(readyView.completionReceipt?.title, 'Merged #271 and completed');
        expect(
          readyView.completionReceipt?.detail,
          'The merge succeeded; closing the work item.',
        );
        expect(readyView.stageWords, 'Ready for review · Merged');

        final floor = buildFloorModel(
          items: [(host: 'studio-box', item: readyItem)],
          independentAgents: const [],
          hosts: const <HostCapacity>[],
          needsYouCount: 0,
          readyPullCount: 0,
          selectedItemId: readyItem.id,
          selectedNodeId: 'ready',
        );
        expect(floor.selectedOrder!.summaryLabel, 'Merged');

        final closedItem = factoryItem(
          state: 'closed',
          completion: completedBatch(),
          prs: [factoryPR(number: 271, state: 'merged')],
        );
        final closedReceipt = completionReceiptOf(closedItem)!;
        expect(closedReceipt.title, 'Merged #271 and completed');
        expect(
          closedReceipt.detail,
          'The pull request merged and this work item is closed.',
        );
      },
    );
  });

  group('a conflict with the base', () {
    FactoryItem repairing({
      String state = 'repairing',
      FactoryDecision? decision,
      List<FactoryEvent> more = const [],
    }) => factoryItem(
      state: state,
      decision: decision,
      completion: _stoppedBatch(),
      history: [
        factoryEvent(1, 'completion_batch_stopped', '#271 failed: $_refusal'),
        factoryEvent(2, 'completion_merge_conflict', 'refused'),
        factoryEvent(3, 'ready_conflicting', 'returning it to draft'),
        ...more,
      ],
    );

    test('the factory repairing it reads as repairing, not as needing you', () {
      final item = repairing();
      final conflict = conflictOfItem(item)!;
      expect(conflict.state, ConflictState.repairing);
      expect(statusOfItem(item), ThreadStatus.running);
      expect(asksOf('local', item), isEmpty);
      expect(
        WorkItemView.of('local', item).stageWords,
        contains('Resolving a conflict'),
      );
    });

    test(
      'the Floor says it is resolving the conflict, not waiting for checks',
      () {
        final item = repairing(state: 'checking');
        final floor = buildFloorModel(
          items: [(host: 'studio-box', item: item)],
          independentAgents: const [],
          hosts: const <HostCapacity>[],
          needsYouCount: 0,
          readyPullCount: 0,
          selectedItemId: item.id,
          selectedNodeId: 'checks',
        );
        final order = floor.selectedOrder!;
        expect(order.summaryLabel, conflictRepairingWords);
        final checks = order.dag.nodes.firstWhere((n) => n.id == 'checks');
        expect(checks.detail, conflictRepairingWords);
      },
    );

    test('one the factory cannot repair is the person, with the reason', () {
      final decision = FactoryDecision.fromJson({
        'id': 'decision-1',
        'kind': 'exhausted',
        'question': '',
        'reason':
            'pull request #271 conflicts with main and the allowance '
            'is spent',
        'effectId': '',
        'createdAt': '2026-11-17T11:00:00Z',
      });
      final item = repairing(state: 'needs_input', decision: decision);
      expect(conflictOfItem(item)!.state, ConflictState.needsYou);
      final ask = asksOf('local', item).single;
      expect(ask.title, conflictAskTitle);
      expect(ask.body, contains('allowance is spent'));
    });

    test('a repair that published is no longer a conflict', () {
      final item = repairing(
        state: 'checking',
        more: [factoryEvent(4, 'effect_completed', 'publish')],
      );
      expect(conflictOfItem(item), isNull);
    });

    test('a ready item that came back from its repair has none', () {
      final item = factoryItem(
        state: 'ready',
        history: [
          factoryEvent(1, 'completion_merge_conflict', 'refused'),
          factoryEvent(2, 'ready_conflicting', 'returning it to draft'),
        ],
      );
      expect(conflictOfItem(item), isNull);
    });

    test('a restack that conflicts is repaired and says so', () {
      final item = factoryItem(
        state: 'checking',
        history: [factoryEvent(1, 'restack_conflict', 'conflicts in a.dart')],
      );
      expect(conflictOfItem(item)!.state, ConflictState.repairing);
    });
  });
}

void _ciWaitTests() {
  group('a wait for checks', () {
    final decision = FactoryDecision.fromJson({
      'id': 'decision-1',
      'kind': 'ci_wait',
      'question': '',
      'reason': 'required checks are still pending',
      'effectId': '',
      'createdAt': '2026-11-17T11:00:00Z',
    });

    test('is never the person: a ci_wait decision is a running item', () {
      final item = factoryItem(state: 'needs_input', decision: decision);
      expect(waitsForChecksItself(item), isTrue);
      expect(statusOfItem(item), ThreadStatus.running);
      expect(matches(item, ItemFilter.needsYou), isFalse);
      expect(asksOf('local', item), isEmpty);
    });

    test('a question still is the person', () {
      final question = FactoryDecision.fromJson({
        'id': 'decision-2',
        'kind': 'question',
        'question': 'Which?',
        'reason': '',
        'effectId': '',
        'createdAt': '2026-11-17T11:00:00Z',
      });
      final item = factoryItem(state: 'needs_input', decision: question);
      expect(statusOfItem(item), ThreadStatus.needsYou);
      expect(asksOf('local', item), isNotEmpty);
    });

    test('a long wait says so while the factory keeps waiting', () {
      final item = factoryItem(
        state: 'checking',
        history: [
          factoryEvent(1, 'ci_wait', 'required checks are still pending'),
        ],
      );
      expect(checksWaitIsLong(item), isTrue);
      expect(statusOfItem(item), ThreadStatus.running);
      expect(asksOf('local', item), isEmpty);
      final done = factoryItem(
        state: 'checking',
        history: [
          factoryEvent(1, 'ci_wait', 'long'),
          factoryEvent(2, 'effect_completed', 'publish'),
        ],
      );
      expect(checksWaitIsLong(done), isFalse);
    });
  });
}
