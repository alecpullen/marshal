import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart' show AgentStatus;
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/fleet_recovery.dart';
import 'package:marshal_app/src/ui/fleet/recovery_panel.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';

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

  group('the recovery control', () {
    test('is offered only where the daemon advertises it', () {
      // An older daemon lists no capability, so the panel hides the control
      // rather than offering a button that answers 404. The daemon's own
      // capability list is the only thing consulted.
      expect(daemonOffersRecoveryControl(null), isFalse);
      expect(daemonOffersRecoveryControl(const []), isFalse);
      expect(
        daemonOffersRecoveryControl(const [
          'sendReceipts',
          'instanceIdentity',
          'workRefs',
          'serverChecks',
        ]),
        isFalse,
      );
      expect(
        daemonOffersRecoveryControl(const ['recoveryControl']),
        isTrue,
      );
      expect(
        daemonOffersRecoveryControl(const [
          'instanceIdentity',
          'recoveryControl',
          'serverChecks',
        ]),
        isTrue,
      );
    });

    test('offers pause only where the fleet holds or will hold the record', () {
      // A record waiting for capacity or brought back can be parked. One
      // already parked has nothing to park, one being brought back is the
      // fleet's to finish, and one recovery could not prove has no runtime.
      const expected = {
        RecoveryState.recoveryWaiting: true,
        RecoveryState.recoveryReady: true,
        RecoveryState.recoveryPaused: false,
        RecoveryState.recoveryRecovering: false,
        RecoveryState.recoveryNeedsIntervention: false,
        RecoveryState.unknown: false,
      };
      for (final MapEntry(key: state, value: pausable) in expected.entries) {
        final row = RecoveryRow(agentId: 'a-1', title: 'Retry', state: state);
        expect(row.canPause, pausable, reason: '$state');
      }
    });

    test('says what came of the action the operator sent', () {
      const sending = RecoverySend.sending(agentId: 'a-1', pause: false);
      expect(sending.sending, isTrue);
      expect(sending.words, 'Resuming…');

      const pausing = RecoverySend.sending(agentId: 'a-1', pause: true);
      expect(pausing.words, 'Pausing…');

      // An accepted action says nothing: the row the daemon answered is the
      // statement, and repeating it would be the panel talking over it.
      const accepted = RecoverySend(
        agentId: 'a-1',
        pause: false,
        state: RecoverySendState.accepted,
      );
      expect(accepted.words, isEmpty);

      // A refusal is the bridge's own words, shown as they are.
      final conflict = RecoverySend.refused(
        'a-1',
        pause: false,
        status: 409,
        detail:
            'bridge: the lifecycle action does not apply to this agent: '
            'agent a-1 is waiting for a capacity slot',
      );
      expect(conflict.state, RecoverySendState.conflict);
      expect(conflict.words, contains('waiting for a capacity slot'));
      expect(conflict.retryable, isFalse);

      // A 503 is retryable after the delay the daemon hinted, because it
      // changed nothing and its recovery will settle.
      final recovering = RecoverySend.refused(
        'a-1',
        pause: true,
        status: 503,
        detail: 'bridge: agent is recovering; retry once it settles',
      );
      expect(recovering.state, RecoverySendState.stillRecovering);
      expect(recovering.retryable, isTrue);
      expect(recovering.retryAfter, recoveryRetryHint);
      expect(recovering.words, contains('2s'));

      // A 404 is a daemon older than the routes rather than a refusal, and its
      // bare "404 page not found" would say nothing useful: the panel says
      // what that means instead.
      final older = RecoverySend.refused(
        'a-1',
        pause: false,
        status: 404,
        detail: '404 page not found',
      );
      expect(older.state, RecoverySendState.unavailable);
      expect(older.words, isNot(contains('404 page not found')));
      expect(older.words, contains('no pause or resume'));
    });
  });

  group('the recovery panel', () {
    // One retained record the operator can resume, as the fleet screen would
    // hold it: the row the daemon answered, and the action it advertised.
    const retained = RecoveryRow(
      agentId: 'a-1',
      title: 'Retry the recovery',
      state: RecoveryState.recoveryNeedsIntervention,
      reason: 'the child no longer holds that session',
      checkout: '/state/work/a-1',
      action: RecoveryAction.recoveryActionResume,
    );

    Widget panel({
      required bool canControl,
      void Function(String agentId)? onResume,
      void Function(String agentId)? onPause,
      RecoverySend? send,
      List<RecoveryRow> rows = const [retained],
    }) => EmberApp(
      brightness: Brightness.light,
      home: FleetRecoveryPanel(
        rows: rows,
        canControl: canControl,
        send: send,
        onResume: onResume,
        onPause: onPause,
      ),
    );

    testWidgets('sends the resume it offers, through the client', (
      tester,
    ) async {
      // The control is only worth offering if pressing it asks the daemon:
      // this wires the panel to a real BridgeClient over a scripted transport,
      // so the button is proven to reach the route rather than a stub.
      final transport = _ScriptedTransport();
      final client = BridgeClient(transport);
      await tester.pumpWidget(
        panel(
          canControl: true,
          onResume: (id) => client.resumeAgent(id),
        ),
      );

      await tester.tap(find.text('Resume'));
      await tester.pumpAndSettle();

      final request = transport.requests.single;
      expect(request.method, 'POST');
      expect(request.path, '/api/agents/a-1/resume');
    });

    testWidgets('sends the pause it offers, where the fleet holds the record', (
      tester,
    ) async {
      final transport = _ScriptedTransport();
      final client = BridgeClient(transport);
      await tester.pumpWidget(
        panel(
          canControl: true,
          onPause: (id) => client.pauseAgent(id),
          rows: const [
            RecoveryRow(
              agentId: 'a-2',
              title: 'Web studio contract',
              state: RecoveryState.recoveryWaiting,
              action: RecoveryAction.recoveryActionWait,
            ),
          ],
        ),
      );

      await tester.tap(find.text('Pause'));
      await tester.pumpAndSettle();

      final request = transport.requests.single;
      expect(request.method, 'POST');
      expect(request.path, '/api/agents/a-2/pause');
    });

    testWidgets('hides the control on a daemon that does not advertise it', (
      tester,
    ) async {
      // An older daemon has no routes: the panel offers no button rather than
      // one that would answer 404.
      await tester.pumpWidget(
        panel(
          canControl: daemonOffersRecoveryControl(const [
            'sendReceipts',
            'instanceIdentity',
          ]),
          onResume: (_) {},
          onPause: (_) {},
        ),
      );

      expect(find.text('Resume'), findsNothing);
      expect(find.text('Pause'), findsNothing);
    });

    testWidgets('shows an accepted send as nothing of its own', (tester) async {
      // The answer is the row the daemon returned: the panel says nothing on
      // top of it.
      await tester.pumpWidget(
        panel(
          canControl: true,
          onResume: (_) {},
          send: const RecoverySend(
            agentId: 'a-1',
            pause: false,
            state: RecoverySendState.accepted,
          ),
        ),
      );

      expect(find.text('Resuming…'), findsNothing);
      expect(find.textContaining('will not do that'), findsNothing);
    });

    testWidgets('shows a conflict in the daemon\'s own words', (tester) async {
      await tester.pumpWidget(
        panel(
          canControl: true,
          onResume: (_) {},
          send: RecoverySend.refused(
            'a-1',
            pause: false,
            status: 409,
            detail:
                'bridge: the lifecycle action does not apply to this agent: '
                'agent a-1 is not paused',
          ),
        ),
      );

      expect(
        find.textContaining('agent a-1 is not paused'),
        findsOneWidget,
      );
    });

    testWidgets('retries a still-recovering send after the hinted delay', (
      tester,
    ) async {
      // The 503 changed nothing and the daemon asked for two seconds: the same
      // request goes out again, once, after the hint.
      final retried = <String>[];
      await tester.pumpWidget(
        panel(
          canControl: true,
          onResume: retried.add,
          send: RecoverySend.refused(
            'a-1',
            pause: false,
            status: 503,
            detail: 'bridge: agent is recovering; retry once it settles',
          ),
        ),
      );

      expect(find.textContaining('try again in 2s'), findsOneWidget);
      expect(retried, isEmpty, reason: 'the retry waits for the hinted delay');

      await tester.pump(recoveryRetryHint);
      expect(retried, ['a-1']);
    });
  });
}

/// A transport that records what was asked and answers an agent row, so a
/// widget test can prove the control reached the route.
class _ScriptedTransport implements Transport {
  final requests = <Request>[];

  @override
  Future<Response> send(Request request) async {
    requests.add(request);
    return const Response(
      status: 202,
      body:
          '{"id":"a-1","project":"/p","status":"idle",'
          '"updatedAt":"2026-11-17T04:00:00Z"}',
    );
  }

  @override
  Stream<String> lines(Request request) =>
      throw UnimplementedError('the recovery control reads no stream');
}
