import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/model/merge_target.dart';

import 'support.dart';

void main() {
  group('runActiveOfItem', () {
    test('a reviewed item whose steps only park it has no active run', () {
      // The December 14 item: its review had finished and the park and
      // set_ready steps it journals next were briefly prepared when the person
      // pressed Merge. None of that is a worker in a turn, so the merge must
      // not carry a run choice.
      final item = factoryItem(
        state: 'ready',
        workers: [
          factoryWorker(role: 'implementer', parked: true),
          factoryWorker(agentId: 'agent-2', role: 'reviewer', parked: true),
        ],
        effects: [
          factoryEffect('review', status: 'completed', workerRole: 'reviewer'),
          factoryEffect('park', status: 'prepared'),
          factoryEffect('set_ready', status: 'prepared'),
        ],
      );

      expect(runActiveOfItem(item), isFalse);
    });

    test('an unparked worker with only a prepared step is between turns', () {
      // The park has not run yet, so the worker is still unparked; but no turn
      // is in flight either, and the merge is not asked to account for one.
      final item = factoryItem(
        state: 'ready',
        workers: [factoryWorker(role: 'implementer')],
        effects: [factoryEffect('park', status: 'prepared')],
      );

      expect(runActiveOfItem(item), isFalse);
    });

    test('a prepared step that starts a turn is not a turn yet', () {
      // A step journalled before it is dispatched waits for the scheduler.
      final item = factoryItem(
        state: 'ready',
        workers: [factoryWorker(role: 'implementer', parked: true)],
        effects: [factoryEffect('implement', status: 'prepared')],
      );

      expect(runActiveOfItem(item), isFalse);
    });

    test('a dispatched implement is an active run', () {
      final item = factoryItem(
        state: 'implementing',
        workers: [factoryWorker(role: 'implementer')],
        effects: [factoryEffect('implement')],
      );

      expect(runActiveOfItem(item), isTrue);
    });

    test('a dispatched review is an active run', () {
      final item = factoryItem(
        state: 'reviewing',
        workers: [factoryWorker(role: 'reviewer')],
        effects: [factoryEffect('review', workerRole: 'reviewer')],
      );

      expect(runActiveOfItem(item), isTrue);
    });

    test('a dispatched resume is an active run', () {
      final item = factoryItem(
        state: 'implementing',
        workers: [factoryWorker(role: 'implementer')],
        effects: [factoryEffect('resume')],
      );

      expect(runActiveOfItem(item), isTrue);
    });

    test('a dispatched spawn is an active run', () {
      final worker = factoryWorker(role: 'implementer');
      final item = factoryItem(
        state: 'implementing',
        workers: [worker],
        effects: [factoryEffect('spawn', worker: worker)],
      );

      expect(runActiveOfItem(item), isTrue);
    });

    test('a dispatched park is not an active run', () {
      // Park, set_ready, publish and restack move the item on; none of them is
      // a worker in a turn.
      for (final kind in const ['park', 'set_ready', 'publish', 'restack']) {
        final item = factoryItem(
          state: 'ready',
          workers: [factoryWorker(role: 'implementer', parked: true)],
          effects: [factoryEffect(kind)],
        );
        expect(
          runActiveOfItem(item),
          isFalse,
          reason: 'a dispatched $kind is not a turn',
        );
      }
    });

    test('an item that owns no run never has an active one', () {
      for (final state in const ['draft', 'closed', 'stopped']) {
        final item = factoryItem(
          state: state,
          workers: [factoryWorker(role: 'implementer')],
          effects: [factoryEffect('implement')],
        );
        expect(
          runActiveOfItem(item),
          isFalse,
          reason: 'a $state item owns no run',
        );
      }
    });
  });

  group('mergeTargetOf', () {
    test('a pull request with only a forge id gives a target', () {
      final item = factoryItem(
        state: 'ready',
        prs: [factoryPR(nodeID: '', forgeID: '847')],
      );
      final target = mergeTargetOf(item);
      expect(target, isNotNull);
      expect(target!.forgeID, '847');
      expect(target.nodeID, '');
    });

    test('a pull request with only a node id gives a target', () {
      final item = factoryItem(
        state: 'ready',
        prs: [factoryPR(nodeID: 'node-412')],
      );
      final target = mergeTargetOf(item);
      expect(target, isNotNull);
      expect(target!.nodeID, 'node-412');
      expect(target.forgeID, '');
    });

    test('a pull request with neither id gives no target', () {
      final item = factoryItem(
        state: 'ready',
        prs: [factoryPR(nodeID: '')],
      );
      expect(mergeTargetOf(item), isNull);
    });

    test('a draft or closed pull request gives no target', () {
      for (final pr in [factoryPR(draft: true), factoryPR(state: 'closed')]) {
        final item = factoryItem(state: 'ready', prs: [pr]);
        expect(
          mergeTargetOf(item),
          isNull,
          reason:
              'a ${pr.draft ? 'draft' : pr.state} pull request is not merged',
        );
      }
    });
  });
}
