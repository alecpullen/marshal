import 'dart:async';
import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:integration_test/integration_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/host.dart' show HostKind, HostReach;
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/composer_model.dart';
import 'package:marshal_app/src/model/fleet_store.dart' show HostView;
import 'package:marshal_app/src/model/hosts_model.dart';
import 'package:marshal_app/src/model/thread_view_state.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/settings/hosts_section.dart';
import 'package:marshal_app/src/ui/thread/thread_composer.dart';

/// The two-device Studio drain journey (release acceptance plan 7, task 2),
/// driven through the real widgets on a device.
///
/// The daemon is stood in for by [_CannedTransport], an in-process transport
/// with canned answers, so this needs no daemon, no tunnel, no proxy and no
/// socket on the device. What it proves is the half a host widget test cannot:
/// the same widgets and models compiled and laid out on a real Linux device.
/// The socket transport itself is exercised by the host tests in
/// `test/ui/settings_hosts_test.dart`, which every `flutter test` run covers.
/// Run this one with a display:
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
    // DaemonInfo requires it, and a document without one is an answer the
    // Studio refuses to read — which would look exactly like an unreachable
    // host and hide whatever the test meant to prove.
    'socket': '/tmp/box.sock',
    'instanceId': 'daemon-box',
    'capabilities': capabilities,
    'projects': <String>[],
    'pinned': <String>[],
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

  testWidgets('one drain is one operation on both devices', (tester) async {
    // The first device reads a host with nothing staged; the second reads the
    // operation the first started. Two answers, so each device sees the host's
    // truth at the moment it asks rather than the first device's model.
    final transport = _CannedTransport()
      ..reply('GET', '/api/daemon', _Answer.json(daemon(operation: null)))
      ..reply('POST', '/api/daemon/update/start', _Answer.json(daemon()))
      ..reply('GET', '/api/daemon', _Answer.json(daemon()));

    final a = HostsModel.fixture(
      [box()],
      drainClient: (_) => BridgeClient(transport),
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
    await a.observeDrain('worker');
    expect(a.drainFor('worker').control, HostDrainControl.permitted);
    expect(
      a.drainFor('worker').status?.operationID ?? '',
      isEmpty,
      reason: 'a staged pair is not an operation',
    );
    expect(a.drainFor('worker').pending, isFalse);

    // One action, sent once, naming the instance and the pair on screen.
    a.selectDrainTarget('worker', 'pair-staged');
    await a.startDrain('worker');
    final sent = transport.requests.where((r) => r.method == 'POST').toList();
    expect(sent, hasLength(1), reason: 'one action is one request');
    expect(jsonDecode(sent.single.body), {
      'instanceId': 'daemon-box',
      'targetId': 'pair-staged',
    });
    expect(sent.single.headers['if-match'], '7');
    expect(a.drainFor('worker').status!.operationID, 'op-4711');

    // The first device closes before the second one reads: what device B sees
    // comes from the host, not from the first device's model.
    closeA();

    final b = HostsModel.fixture(
      [box()],
      drainClient: (_) => BridgeClient(transport),
      drainTimer: (_, _) => _NeverTimer(),
    );
    addTearDown(b.dispose);
    expect(b.drainFor('worker').status, isNull);
    await b.observeDrain('worker');
    expect(
      b.drainFor('worker').status?.operationID,
      'op-4711',
      reason: 'the second device reads the same operation from the host',
    );
  });

  testWidgets('a blocker names the parked turn and opens its work', (
    tester,
  ) async {
    final transport = _CannedTransport()
      ..reply(
        'GET',
        '/api/daemon',
        _Answer.json(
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
    final model = HostsModel.fixture(
      [box()],
      drainClient: (_) => BridgeClient(transport),
      drainTimer: (_, _) => _NeverTimer(),
    );
    addTearDown(model.dispose);
    await model.observeDrain('worker');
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
    // The start's answer is lost, and so is the read that would reconcile it —
    // the stale-tunnel case. Nothing may be inferred as a success from either.
    final transport = _CannedTransport()
      ..reply('GET', '/api/daemon', _Answer.json(daemon(operation: null)))
      ..reply('POST', '/api/daemon/update/start', const _Answer(0, ''))
      ..reply('GET', '/api/daemon', const _Answer(0, ''));
    final model = HostsModel.fixture(
      [box()],
      drainClient: (_) => BridgeClient(transport),
      drainTimer: (_, _) => _NeverTimer(),
    );
    addTearDown(model.dispose);
    await model.observeDrain('worker');
    expect(
      model.drainFor('worker').status?.operationID ?? '',
      isEmpty,
      reason: 'the host holds a staged pair and no operation',
    );

    model.selectDrainTarget('worker', 'pair-staged');
    await model.startDrain('worker');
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
    expect(
      lost.pending,
      isFalse,
      reason: 'nothing was recorded, so nothing runs',
    );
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

/// One canned answer to a route.
class _Answer {
  const _Answer(this.status, this.body);

  _Answer.json(Object body) : this(200, jsonEncode(body));

  final int status;
  final String body;
}

/// One request the widgets sent, as the journey asserts on it.
class _Sent {
  const _Sent({
    required this.method,
    required this.path,
    required this.body,
    required this.headers,
  });

  final String method;
  final String path;
  final String body;
  final Map<String, String> headers;
}

/// A transport that answers the routes this journey canned, in the order they
/// were canned: a route with several answers gives one per request, and the
/// last answer repeats. Status 0 is a lost answer, which throws the way a
/// dropped connection does.
class _CannedTransport implements Transport {
  final _routes = <String, List<_Answer>>{};
  final requests = <_Sent>[];

  void reply(String method, String path, _Answer answer) =>
      _routes.putIfAbsent('$method $path', () => []).add(answer);

  @override
  Future<Response> send(Request request) async {
    requests.add(
      _Sent(
        method: request.method,
        path: request.path,
        body: request.body == null ? '' : jsonEncode(request.body),
        headers: {
          for (final entry in request.headers.entries)
            entry.key.toLowerCase(): entry.value,
        },
      ),
    );
    final queued = _routes['${request.method} ${request.path}'];
    if (queued == null || queued.isEmpty) {
      throw BridgeFailure(
        404,
        'no canned answer for ${request.method} ${request.path}',
      );
    }
    final answer = queued.length == 1 ? queued.single : queued.removeAt(0);
    if (answer.status == 0) {
      throw BridgeFailure(0, 'the answer was lost');
    }
    return Response(
      status: answer.status,
      headers: const {'content-type': 'application/json'},
      body: answer.body,
    );
  }

  @override
  Stream<String> lines(Request request) async* {
    final response = await send(request);
    for (final line in const LineSplitter().convert(response.body)) {
      yield line;
    }
  }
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
