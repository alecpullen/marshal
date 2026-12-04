import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart' show AgentStatus;
import 'package:marshal_app/src/model/fleet_recovery.dart';

/// Plan 1.3's Flutter half of the recovery contract: each state reads
/// distinctly, the lost turn is reported as interrupted rather than finished,
/// and a mixed-version daemon that omits the fields reports nothing at all
/// rather than inventing "ready".
void main() {
  group('a recovery row', () {
    test('names each state the operator must tell apart', () {
      const words = {
        RecoveryState.recoveryWaiting: 'Waiting for capacity',
        RecoveryState.recoveryRecovering: 'Recovering',
        RecoveryState.recoveryPaused: 'Paused',
        RecoveryState.recoveryReady: 'Ready',
        RecoveryState.recoveryNeedsIntervention: 'Needs intervention',
      };
      for (final MapEntry(key: state, value: word) in words.entries) {
        final row = RecoveryRow(agentId: 'a-1', title: 'Retry', state: state);
        expect(row.stateWord, word, reason: '$state');
      }
    });

    test('offers resume only where the operator has something to send', () {
      // The fleet moves a waiting or recovering record itself; a paused or
      // uncertain one is the operator's to resume.
      const expected = {
        RecoveryState.recoveryWaiting: false,
        RecoveryState.recoveryRecovering: false,
        RecoveryState.recoveryPaused: true,
        RecoveryState.recoveryReady: false,
        RecoveryState.recoveryNeedsIntervention: true,
      };
      for (final MapEntry(key: state, value: resumable) in expected.entries) {
        final row = RecoveryRow(
          agentId: 'a-1',
          title: 'Retry',
          state: state,
          action: resumable
              ? RecoveryAction.recoveryActionResume
              : RecoveryAction.recoveryActionWait,
        );
        expect(row.canResume, resumable, reason: '$state');
      }
      // A ready record's action is nothing at all.
      const ready = RecoveryRow(
        agentId: 'a-1',
        title: 'Retry',
        state: RecoveryState.recoveryReady,
        action: RecoveryAction.recoveryActionNone,
      );
      expect(ready.canResume, isFalse);
    });

    test('never reports a lost turn as finished', () {
      const interrupted = RecoveryRow(
        agentId: 'a-1',
        title: 'Retry',
        state: RecoveryState.recoveryNeedsIntervention,
        lastTurn: TurnState.turnInterrupted,
      );
      expect(interrupted.lastTurnWord, contains('interrupted'));
      // Unknown says nothing rather than guessing.
      const unknown = RecoveryRow(
        agentId: 'a-1',
        title: 'Retry',
        state: RecoveryState.recoveryWaiting,
        lastTurn: TurnState.turnUnknown,
      );
      expect(unknown.lastTurnWord, isEmpty);
      // An older daemon that named no turn says nothing either.
      const silent = RecoveryRow(
        agentId: 'a-1',
        title: 'Retry',
        state: RecoveryState.recoveryWaiting,
      );
      expect(silent.lastTurnWord, isEmpty);
    });

    test("shows the daemon's reason, or the state's own words", () {
      const withReason = RecoveryRow(
        agentId: 'a-1',
        title: 'Retry',
        state: RecoveryState.recoveryNeedsIntervention,
        reason: 'the child no longer holds that session',
      );
      expect(withReason.detail, 'the child no longer holds that session');
      const withoutReason = RecoveryRow(
        agentId: 'a-1',
        title: 'Retry',
        state: RecoveryState.recoveryPaused,
      );
      expect(withoutReason.detail, 'Paused');
    });
  });

  group('the rows a daemon reports', () {
    AgentStatus agent(Map<String, Object?> json) => AgentStatus.fromJson({
      'id': 'a-1',
      'project': '/p',
      'status': 'idle',
      'updatedAt': '2026-11-17T04:00:00Z',
      ...json,
    });

    test('are only the agents carrying a recovery block', () {
      final rows = recoveryRows([
        agent({
          'recovery': {
            'state': 'needs-intervention',
            'reason': 'the child no longer holds that session',
            'checkout': '/state/work/a-1',
            'lastTurn': 'interrupted',
            'action': 'resume',
          },
        }),
        // A live agent: no block, so no row and no invented state.
        agent({'id': 'a-2'}),
      ]);
      expect(rows, hasLength(1));
      expect(rows.single.agentId, 'a-1');
      expect(rows.single.state, RecoveryState.recoveryNeedsIntervention);
      expect(rows.single.canResume, isTrue);
      expect(rows.single.checkout, '/state/work/a-1');
      expect(rows.single.lastTurn, TurnState.turnInterrupted);
    });

    test('are empty for a mixed-version daemon that omits the fields', () {
      // An older daemon's agent document: no recovery key at all. Its absence
      // is "no recovery to report", never "ready".
      final older = agent({'status': 'idle'});
      expect(older.recovery, isNull);
      expect(recoveryRows([older]), isEmpty);
    });
  });

  group('the fleet summary', () {
    test('is null when the daemon reported none', () {
      // An older daemon, or one that never restarted with work retained.
      expect(RecoveryCapacity.of(null), isNull);
    });

    test('names capacity first, then each state with work in it', () {
      final capacity = RecoveryCapacity.of(
        DaemonRecovery.fromJson({
          'capacity': 2,
          'running': 2,
          'waiting': 1,
          'recovering': 1,
          'paused': 1,
          'ready': 0,
          'needsIntervention': 1,
        }),
      );
      expect(capacity, isNotNull);
      expect(capacity!.words, contains('2 of 2 slots in use'));
      expect(capacity.words, contains('1 waiting'));
      expect(capacity.words, contains('1 need you'));
      // A state with nothing in it is not spelled out.
      expect(capacity.words, isNot(contains('ready')));
    });

    test('says so when the fleet has no slot limit', () {
      final capacity = RecoveryCapacity.of(
        DaemonRecovery.fromJson({
          'capacity': 0,
          'running': 3,
          'waiting': 0,
          'recovering': 0,
          'paused': 0,
          'ready': 0,
          'needsIntervention': 0,
        }),
      );
      expect(capacity!.words, contains('no slot limit'));
    });
  });
}
