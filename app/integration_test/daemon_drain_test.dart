import 'dart:async';
import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:integration_test/integration_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/host.dart' show HostKind, HostReach;
import 'package:marshal_app/src/model/composer_model.dart';
import 'package:marshal_app/src/model/fleet_store.dart' show HostView;
import 'package:marshal_app/src/model/hosts_model.dart';
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/settings/hosts_section.dart';
import 'package:marshal_app/src/ui/thread/thread_composer.dart';

import '../test/support/fake_bridge.dart';
import '../test/support/sockets.dart';

/// The two-device Studio drain journey (release acceptance plan 7, task 2),
/// driven through the real widgets on a device.
///
/// The fixture is the same fake bridge the widget tests use, standing in for
/// one host's daemon, so this needs no daemon, no tunnel and no proxy. The
/// widget half of the same flow runs everywhere in `test/ui/settings_hosts_test.dart`;
/// this one needs a display:
/// `flutter test integration_test/daemon_drain_test.dart -d linux`.
void main() {
  IntegrationTestWidgetsFlutterBinding.ensureInitialized();

  final now = DateTime.utc(2026, 12, 10, 9, 30);

  Map<String, dynamic> daemon({
    String? staged = '1.9.0',
    String? operation = 'op-4711',
    String phase = 'draining',
    List<Map<String, dynamic>> blockers = const [],
    List<String> capabilities = const [
      'durableRestartDrain',
      'studioDrainControl',
    ],
  }) => {
    'version': '1.8.2',
    'profile': 'local',
    'pid': 4711,
    'startedAt': now.subtract(const Duration(hours: 3)).millisecondsSinceEpoch,
    'instanceId': 'daemon-box',
    'capabilities': capabilities,
    'projects': <Object?>[],
    'pinned': <Object?>[],
    'children': <Object?>[],
    'hosts': <Object?>[],
    if (staged != null || operation != null)
      'drain': {
        'instanceId': 'daemon-box',
        'operationId': ?operation,
        'revision': 7,
        'phase': operation == null ? '' : phase,
        'running': {'id': 'pair-running', 'version': '1.8.2'},
        if (staged != null) 'target': {'id': 'pair-staged', 'version': staged},
        if (staged != null) 'staged': {'id': 'pair-staged', 'version': staged},
        'observedAt': now.millisecondsSinceEpoch,
        if (blockers.isNotEmpty) 'blockers': blockers,
      },
  };

  HostView box() => HostView(
    name: 'worker',
    kind: HostKind.server,
    reach: HostReach.live,
    lastContact: now,
    destination: 'me@worker',
  );

  FakeReply json(Object body, [int status = 200]) => FakeReply(
    status,
    headers: const {'content-type': 'application/json'},
    body: jsonEncode(body),
  );

  /// Waits for [check], letting the socket answer meanwhile.
  Future<void> until(bool Function() check, String reason) async {
    for (var i = 0; i < 400; i++) {
      if (check()) return;
      await Future<void>.delayed(const Duration(milliseconds: 10));
    }
    fail('never became true: $reason');
  }

  testWidgets('one drain is one operation on both devices', (tester) async {
    final socket = await socketBridge('drain.sock');
    final bridge = socket.bridge;
    bridge
      ..reply('GET', '/api/daemon', json(daemon(operation: null)))
      ..reply(
        'POST',
        '/api/daemon/update/start',
        json({'drain': daemon()['drain']}),
      );

    // Each device reaches the host through its own client: nothing in one
    // device's client is what the other reads.
    final a = HostsModel.fixture(
      [box()],
      drainClient: (_) => BridgeClient(socket.transport),
      drainTimer: (_, _) => _NeverTimer(),
    );
    var aClosed = false;
    void closeA() {
      if (aClosed) return;
      aClosed = true;
      a.dispose();
    }

    addTearDown(closeA);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: HostsSection(model: a, now: now),
      ),
    );
    await tester.pumpAndSettle();
    // A socket read is real I/O, and the widget-test binding never completes one
    // outside runAsync: without this the read below would wait forever on a
    // future the fake clock never advances.
    await tester.runAsync(() async {
      unawaited(a.observeDrain('worker'));
      await until(
        () => a.drainFor('worker').status != null,
        'the update arrives',
      );
    });
    expect(a.drainFor('worker').control, HostDrainControl.permitted);
    expect(a.drainFor('worker').status!.staged!.version, '1.9.0');
    expect(a.drainFor('worker').pending, isFalse);

    // One action, sent once, naming the instance and the pair on screen.
    a.selectDrainTarget('worker', 'pair-staged');
    await tester.runAsync(() => a.startDrain('worker'));
    final sent = bridge.requests.lastWhere((r) => r.method == 'POST');
    expect(jsonDecode(sent.body), {
      'instanceId': 'daemon-box',
      'targetId': 'pair-staged',
    });
    expect(sent.headers['if-match'], '7');

    // The first device closes before the second one reads: what device B sees
    // comes from the host, not from the first device's model.
    closeA();

    final b = HostsModel.fixture(
      [box()],
      drainClient: (_) => BridgeClient(socket.transport),
      drainTimer: (_, _) => _NeverTimer(),
    );
    addTearDown(b.dispose);
    expect(b.drainFor('worker').status, isNull);
    await tester.runAsync(() async {
      unawaited(b.observeDrain('worker'));
      await until(
        () => b.drainFor('worker').status?.operationID == 'op-4711',
        'the second device reads the same operation',
      );
    });
  });

  testWidgets('a blocker names the parked turn and opens its work', (
    tester,
  ) async {
    final socket = await socketBridge('drain-blocker.sock');
    final bridge = socket.bridge;
    bridge.reply(
      'GET',
      '/api/daemon',
      json(
        daemon(
          blockers: [
            {
              'owner': 'project:/home/u/marshal',
              'name': 'marshal',
              'generation': 2,
              'running': 1,
              'detail': 'a turn in sess-1',
              'work': {
                'instanceId': 'daemon-box',
                'kind': 'session',
                'id': 'sess-1',
              },
            },
          ],
        ),
      ),
    );
    final client = BridgeClient(socket.transport);
    final model = HostsModel.fixture(
      [box()],
      drainClient: (_) => client,
      drainTimer: (_, _) => _NeverTimer(),
    );
    addTearDown(model.dispose);
    await tester.runAsync(() async {
      unawaited(model.observeDrain('worker'));
      await until(
        () => model.drainFor('worker').blockers.isNotEmpty,
        'the blocker arrives',
      );
    });
    expect(model.drainFor('worker').blockers.single.running, 1);

    final opened = <String>[];
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SingleChildScrollView(
          child: HostDetail(
            model: model,
            host: box(),
            now: now,
            onOpenWork: (place) => opened.add('${place.host}/${place.id}'),
          ),
        ),
      ),
    );
    await tester.pumpAndSettle();
    expect(find.textContaining('sess-1'), findsWidgets);
    await tester.tap(find.text('marshal').last);
    await tester.pumpAndSettle();
    expect(opened, ['worker/sess-1']);
  });

  testWidgets('a lost answer never reads as a restart', (tester) async {
    final socket = await socketBridge('drain-lost.sock');
    final bridge = socket.bridge;
    bridge
      ..reply('GET', '/api/daemon', json(daemon(operation: null)))
      ..reply('POST', '/api/daemon/update/start', const FakeReply(0));
    final client = BridgeClient(socket.transport);
    final model = HostsModel.fixture(
      [box()],
      drainClient: (_) => client,
      drainTimer: (_, _) => _NeverTimer(),
    );
    addTearDown(model.dispose);
    await tester.runAsync(() async {
      unawaited(model.observeDrain('worker'));
      await until(
        () => model.drainFor('worker').status != null,
        'the update arrives',
      );
    });

    model.selectDrainTarget('worker', 'pair-staged');
    await tester.runAsync(() => model.startDrain('worker'));
    final lost = model.drainFor('worker');
    expect(lost.action, HostDrainAction.unknown);
    expect(
      lost.status?.phase,
      isNot(DrainPhase.drainPhaseActive),
      reason: 'a lost answer is not an activation',
    );
    expect(
      lost.status?.phase,
      DrainPhase.unknown,
      reason: 'the host reported no phase, and nothing was inferred from it',
    );
    expect(lost.pending, isFalse, reason: 'nothing was recorded, so nothing runs');
  });

  testWidgets('an unsent draft and a queue receipt read differently', (
    tester,
  ) async {
    Future<void> show(DraftReceipt receipt, String want) async {
      final view = ThreadViewState();
      final composer = ComposerModel.fixture(
        view: view,
        draftReceipt: receipt,
        host: 'worker',
      );
      addTearDown(composer.dispose);
      addTearDown(view.dispose);
      await tester.pumpWidget(
        EmberApp(
          brightness: Brightness.light,
          home: SingleChildScrollView(
            child: ThreadComposer(model: composer, view: view),
          ),
        ),
      );
      await tester.pumpAndSettle();
      final other = want == 'Queued on worker'
          ? 'Draft kept on this device'
          : 'Queued on worker';
      expect(find.textContaining(want), findsWidgets);
      expect(
        find.textContaining(other),
        findsNothing,
        reason: 'a queued send and a kept draft never read alike',
      );
    }

    // A send the daemon durably recorded is the only one called queued.
    await show(
      const DraftReceipt(
        placement: DraftPlacement.queued,
        host: 'worker',
        queuedID: 'held-1',
      ),
      'Queued on worker',
    );
    // A drain that refused it before any side effect left the text here.
    await show(
      const DraftReceipt(placement: DraftPlacement.kept, host: 'worker'),
      'Draft kept on this device',
    );
  });
}

/// A timer that never fires, so a fixture leaves none behind.
class _NeverTimer implements Timer {
  @override
  bool get isActive => false;
  @override
  int get tick => 0;
  @override
  void cancel() {}
}
