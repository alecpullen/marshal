import 'dart:async';
import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart' as contract;
import 'package:marshal_app/src/client/fleet_profiles.dart' show FleetProfiles;
import 'package:marshal_app/src/client/host.dart' show HostKind, HostReach;
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/fleet_store.dart' show HostView;
import 'package:marshal_app/src/model/hosts_model.dart';

/// One host's bridge, as a test scripts it: the daemon document it answers
/// with now, and what its update routes say.
///
/// It is a [Transport] rather than a client double, so the routes, the
/// `If-Match` header and the body are the real client's (client/
/// bridge_client.dart), and the model is exercised through the read it is told
/// to use.
class _HostBridge implements Transport {
  _HostBridge(this.document);

  /// What GET /api/daemon answers, read when the request arrives.
  Map<String, dynamic> document;

  /// Every request, in order.
  final requests = <Request>[];

  /// Every request's route, as "METHOD /path".
  List<String> get routes => [
    for (final request in requests) '${request.method} ${request.path}',
  ];

  /// Every update route (a POST) this host received.
  List<Request> get posts => [
    for (final request in requests)
      if (request.method == 'POST') request,
  ];

  /// What the update routes answer, and the status they answer with.
  Map<String, dynamic> answer = const {'error': ''};
  int answerStatus = 200;

  /// Thrown instead of an answer by the next update route, when set: a
  /// response that was lost rather than refused.
  Object? refuseNext;

  /// Thrown instead of the document by every read, when set: a host nothing
  /// answers on.
  Object? offline;

  /// Held reads wait for it before answering, so a test can land one late.
  Completer<void>? hold;

  BridgeClient get client => BridgeClient(this);

  int get reads => routes.where((route) => route == 'GET /api/daemon').length;

  @override
  Future<Response> send(Request request) async {
    requests.add(request);
    if (request.path == '/api/daemon') {
      final stop = offline;
      if (stop != null) throw stop;
      // The document is read now and answered later: a held read carries what
      // the host said when it was asked, which is the late answer a host
      // switch, a reconnect or a repointed alias leaves behind.
      final body = jsonEncode(document);
      final wait = hold;
      if (wait != null) await wait.future;
      return Response(status: 200, body: body);
    }
    final refusal = refuseNext;
    if (refusal != null) {
      refuseNext = null;
      throw refusal;
    }
    return Response(status: answerStatus, body: jsonEncode(answer));
  }

  @override
  Stream<String> lines(Request request) => throw UnimplementedError();
}

/// A lost answer: the request reached the host and nothing came back.
class _Lost implements Exception {
  const _Lost();

  @override
  String toString() => 'the connection closed before the host answered';
}

/// The ticks a pending operation's refresh schedules, so a test fires one
/// itself and asserts the model cancels it when it no longer needs it.
class _Tickers {
  final ticks = <void Function()>[];
  final cancelled = <int>[];

  int get scheduled => ticks.length;

  Timer call(Duration every, void Function() tick) {
    ticks.add(tick);
    return _FakeTimer(this, ticks.length - 1);
  }
}

class _FakeTimer implements Timer {
  _FakeTimer(this._owner, this._id);

  final _Tickers _owner;
  final int _id;
  bool _active = true;

  @override
  bool get isActive => _active;

  @override
  int get tick => 0;

  @override
  void cancel() {
    if (!_active) return;
    _active = false;
    _owner.cancelled.add(_id);
  }
}

/// One daemon's document, for [instance]'s daemon (contract.DaemonInfo).
Map<String, dynamic> _daemonDocument({
  String? instance,
  String version = '1.2.3',
  List<String> capabilities = const [
    'durableRestartDrain',
    'studioDrainControl',
  ],
  Map<String, dynamic>? drain,
  Map<String, dynamic>? restart,
}) => {
  'version': version,
  'profile': 'local',
  'pid': 7,
  'startedAt': 1763300000000,
  'socket': '/tmp/${instance ?? 'legacy'}.sock',
  'instanceId': ?instance,
  if (capabilities.isNotEmpty) 'capabilities': capabilities,
  'projects': <String>[],
  'pinned': <String>[],
  'children': <Object?>[],
  'drain': ?drain,
  'restart': ?restart,
};

/// One drain status, as a host reports it (contract.DrainStatus). Two daemons
/// can run one build and still be different pairs: [targetId] is what names a
/// pair, and the version is only what it reports.
Map<String, dynamic> _drainStatus({
  required String instance,
  String? operation = 'op-1',
  int revision = 4,
  String phase = 'draining',
  String runningId = 'pair-0',
  String targetId = 'pair-1',
  String version = '1.2.3',
  int observedAt = 1763300100000,
  List<Map<String, dynamic>> blockers = const [],
}) => {
  'instanceId': instance,
  'operationId': ?operation,
  'revision': revision,
  'phase': phase,
  'running': {'id': runningId, 'version': '1.2.2'},
  'target': {'id': targetId, 'version': version},
  'staged': {'id': targetId, 'version': version},
  'observedAt': observedAt,
  if (blockers.isNotEmpty) 'blockers': blockers,
};

HostView _row(String name, {HostReach reach = HostReach.live}) => HostView(
  name: name,
  kind: HostKind.server,
  reach: reach,
  lastContact: DateTime.utc(2026, 12, 10, 9, 0),
);

/// Settings › Hosts' model over [bridges], one host's client per name.
HostsModel _model(Map<String, _HostBridge> bridges, {_Tickers? tickers}) =>
    HostsModel(
      () => [for (final name in bridges.keys) _row(name)],
      drainClient: (name) => bridges[name]!.client,
      drainTimer: tickers?.call,
    );

/// The hosts commands, as the model runs them: a removal is what a test does,
/// and the answer is that it happened.
class _Profiles implements FleetProfiles {
  @override
  bool get supported => true;

  @override
  Future<void> add(String name, String destination) async {}

  @override
  Future<void> remove(String name) async {}
}

void main() {
  test(
    'two hosts sharing a build version keep their own instance and pair',
    () async {
      // Strix and a second box run the same build: the version cannot tell them
      // apart, so the instance names the daemon and the pair names the target.
      final box = _HostBridge(
        _daemonDocument(
          instance: 'daemon-box',
          drain: _drainStatus(instance: 'daemon-box', revision: 4),
        ),
      );
      final lab = _HostBridge(
        _daemonDocument(
          instance: 'daemon-lab',
          drain: _drainStatus(
            instance: 'daemon-lab',
            revision: 9,
            targetId: 'pair-lab',
          ),
        ),
      );
      final model = _model({'box': box, 'lab': lab});

      await model.observeDrain('box');
      await model.observeDrain('lab');

      expect(box.document['version'], lab.document['version']);
      expect(model.drainFor('box').instanceId, 'daemon-box');
      expect(model.drainFor('lab').instanceId, 'daemon-lab');
      expect(model.drainFor('box').status?.target?.id, 'pair-1');
      expect(model.drainFor('lab').status?.target?.id, 'pair-lab');
      expect(model.drainFor('box').control, HostDrainControl.permitted);

      model.selectDrainTarget('box', 'pair-1');
      box.answer = {
        'drain': _drainStatus(
          instance: 'daemon-box',
          revision: 5,
          phase: 'installing',
        ),
        'error': '',
      };
      await model.startDrain('box');

      expect(lab.posts, isEmpty, reason: 'an action reaches the host it names');
      final start = box.posts.single;
      expect(start.path, '/api/daemon/update/start');
      expect(
        start.headers['If-Match'],
        '4',
        reason: 'the revision of the status the sheet displayed',
      );
      expect(start.body, {'instanceId': 'daemon-box', 'targetId': 'pair-1'});
      expect(model.drainFor('box').status?.revision, 5, reason: 'the answer');
      expect(model.drainFor('box').action, HostDrainAction.none);
      expect(
        model.drainFor('lab').status?.revision,
        9,
        reason: 'lab is its own',
      );
    },
  );

  test(
    'an alias repointed at another daemon forgets what the first said',
    () async {
      final box = _HostBridge(
        _daemonDocument(
          instance: 'daemon-a',
          drain: _drainStatus(instance: 'daemon-a', targetId: 'pair-a'),
        ),
      );
      final model = _model({'box': box});
      await model.observeDrain('box');
      model.selectDrainTarget('box', 'pair-a');
      expect(model.drainFor('box').status, isNotNull);

      // The same name now reaches a replacement daemon: another instance, and
      // nothing draining there.
      box.document = _daemonDocument(instance: 'daemon-b');
      await model.observeDrain('box');

      final drain = model.drainFor('box');
      expect(drain.instanceId, 'daemon-b');
      expect(
        drain.status,
        isNull,
        reason: 'the first daemon’s operation is not the second one’s',
      );
      expect(drain.targetId, isNull, reason: 'nothing on it is staged');
    },
  );

  test('a late answer cannot overwrite the state that replaced it', () async {
    final box = _HostBridge(
      _daemonDocument(
        instance: 'daemon-a',
        drain: _drainStatus(instance: 'daemon-a', targetId: 'pair-a'),
      ),
    );
    final model = _model({'box': box});

    final held = Completer<void>();
    box.hold = held;
    final slow = model.observeDrain('box');

    // A repointed alias answers first, while the first read is still open.
    box.hold = null;
    box.document = _daemonDocument(
      instance: 'daemon-b',
      drain: _drainStatus(instance: 'daemon-b', targetId: 'pair-b'),
    );
    await model.observeDrain('box');
    held.complete();
    await slow;

    final drain = model.drainFor('box');
    expect(drain.instanceId, 'daemon-b');
    expect(drain.status?.target?.id, 'pair-b');
  });

  test('a stale answer for one host never reaches another', () async {
    final box = _HostBridge(
      _daemonDocument(
        instance: 'daemon-box',
        drain: _drainStatus(instance: 'daemon-box', targetId: 'pair-box'),
      ),
    );
    final lab = _HostBridge(
      _daemonDocument(
        instance: 'daemon-lab',
        drain: _drainStatus(instance: 'daemon-lab', targetId: 'pair-lab'),
      ),
    );
    final model = _model({'box': box, 'lab': lab});

    final held = Completer<void>();
    box.hold = held;
    final slow = model.observeDrain('box');
    await model.observeDrain('lab');
    held.complete();
    await slow;

    expect(model.drainFor('lab').instanceId, 'daemon-lab');
    expect(model.drainFor('lab').status?.target?.id, 'pair-lab');
    expect(model.drainFor('box').instanceId, 'daemon-box');
  });

  test(
    'a lost start answer is read back before anything else is done',
    () async {
      final box = _HostBridge(
        _daemonDocument(
          instance: 'daemon-a',
          drain: _drainStatus(
            instance: 'daemon-a',
            phase: 'installing',
            targetId: 'pair-a',
          ),
        ),
      );
      final model = _model({'box': box});
      await model.observeDrain('box');
      model.selectDrainTarget('box', 'pair-a');

      // The request leaves and nothing comes back, and the host is not
      // answering either: what happened is unknown, not a success.
      box.refuseNext = const _Lost();
      box.offline = const _Lost();
      await model.startDrain('box');

      expect(box.routes, [
        'GET /api/daemon',
        'POST /api/daemon/update/start',
        'GET /api/daemon',
      ], reason: 'a lost answer is followed by a read');
      final lost = model.drainFor('box');
      expect(lost.action, HostDrainAction.unknown);
      expect(
        lost.status?.phase,
        contract.DrainPhase.drainPhaseInstalling,
        reason: 'the last confirmed status is not rewritten',
      );
      expect(lost.reachable, isFalse);

      // Until a read says what happened, a second click is not a second
      // request.
      await model.startDrain('box');
      expect(box.posts, hasLength(1));

      // The read that gets through settles it: the daemon's own status, and no
      // action left pending.
      box.offline = null;
      box.document = _daemonDocument(
        instance: 'daemon-a',
        drain: _drainStatus(instance: 'daemon-a', revision: 5),
      );
      await model.observeDrain('box');
      expect(model.drainFor('box').action, HostDrainAction.none);
      expect(model.drainFor('box').status?.revision, 5);
    },
  );

  test(
    'a lost withdraw answer is read back, not called a withdrawal',
    () async {
      final box = _HostBridge(
        _daemonDocument(
          instance: 'daemon-a',
          drain: _drainStatus(instance: 'daemon-a', operation: 'op-a'),
        ),
      );
      final model = _model({'box': box});
      await model.observeDrain('box');

      box.refuseNext = const _Lost();
      box.offline = const _Lost();
      await model.withdrawDrain('box');

      expect(box.routes.last, 'GET /api/daemon');
      expect(box.posts.single.path, '/api/daemon/update/withdraw');
      expect(box.posts.single.body, {
        'instanceId': 'daemon-a',
        'drainId': 'op-a',
      });
      expect(model.drainFor('box').action, HostDrainAction.unknown);
      expect(
        model.drainFor('box').status?.phase,
        contract.DrainPhase.drainPhaseDraining,
        reason: 'nothing says it was withdrawn until the host does',
      );

      box.offline = null;
      box.document = _daemonDocument(
        instance: 'daemon-a',
        drain: _drainStatus(
          instance: 'daemon-a',
          revision: 6,
          phase: 'withdrawn',
        ),
      );
      await model.observeDrain('box');
      expect(
        model.drainFor('box').status?.phase,
        contract.DrainPhase.drainPhaseWithdrawn,
      );
      expect(model.drainFor('box').action, HostDrainAction.none);
    },
  );

  test('an unreachable host keeps its last confirmed facts and time', () async {
    final observed = DateTime.utc(2026, 12, 10, 8, 55);
    final box = _HostBridge(
      _daemonDocument(
        instance: 'daemon-a',
        drain: _drainStatus(
          instance: 'daemon-a',
          observedAt: observed.millisecondsSinceEpoch,
        ),
      ),
    );
    final model = _model({'box': box});
    await model.observeDrain('box');

    box.offline = const _Lost();
    await model.observeDrain('box');

    final drain = model.drainFor('box');
    expect(drain.reachable, isFalse);
    expect(drain.error, contains('the connection closed'));
    expect(
      drain.status?.phase,
      contract.DrainPhase.drainPhaseDraining,
      reason: 'a host that stops answering says nothing new',
    );
    expect(drain.confirmedAt, observed);
    expect(drain.instanceId, 'daemon-a');
  });

  test(
    'a daemon older than the drain keeps its legacy waiting reason',
    () async {
      final box = _HostBridge(
        _daemonDocument(
          instance: null,
          capabilities: const [],
          restart: {
            'reasons': <String>[],
            'waitingFor': '2 project runs',
            'refused': '',
          },
        ),
      );
      final model = _model({'box': box});
      await model.observeDrain('box');

      final drain = model.drainFor('box');
      expect(drain.control, HostDrainControl.unavailable);
      expect(drain.status, isNull, reason: 'it reports no operation');
      expect(drain.legacy?.waitingFor, '2 project runs');

      model.selectDrainTarget('box', 'pair-a');
      await model.startDrain('box');
      await model.withdrawDrain('box');

      expect(
        box.posts,
        isEmpty,
        reason: 'no fallback restart and no control it does not advertise',
      );
    },
  );

  test('a host without Studio control is read-only, not a restart', () async {
    final box = _HostBridge(
      _daemonDocument(
        instance: 'daemon-a',
        capabilities: const ['durableRestartDrain'],
        drain: _drainStatus(
          instance: 'daemon-a',
          phase: 'draining',
          targetId: 'pair-a',
        ),
      ),
    );
    final model = _model({'box': box});
    await model.observeDrain('box');

    final drain = model.drainFor('box');
    expect(drain.control, HostDrainControl.readOnly);
    expect(
      drain.status?.phase,
      contract.DrainPhase.drainPhaseDraining,
      reason: 'what the host does report is still read',
    );

    model.selectDrainTarget('box', 'pair-a');
    await model.startDrain('box');
    await model.withdrawDrain('box');
    expect(box.posts, isEmpty);
  });

  test(
    'a conflict shows the host’s new state and asks for a selection',
    () async {
      final box = _HostBridge(
        _daemonDocument(
          instance: 'daemon-a',
          drain: _drainStatus(
            instance: 'daemon-a',
            revision: 4,
            phase: 'draining',
            targetId: 'pair-a',
          ),
        ),
      );
      final model = _model({'box': box});
      await model.observeDrain('box');
      model.selectDrainTarget('box', 'pair-a');

      box.answerStatus = 412;
      box.answer = {
        'drain': _drainStatus(
          instance: 'daemon-a',
          revision: 5,
          phase: 'target_changed',
          targetId: 'pair-b',
        ),
        'error': 'the staged build changed',
      };
      // The read that follows the refusal shows a different target.
      box.document = _daemonDocument(
        instance: 'daemon-a',
        drain: _drainStatus(
          instance: 'daemon-a',
          revision: 5,
          phase: 'target_changed',
          targetId: 'pair-b',
        ),
      );
      await model.startDrain('box');

      final refused = model.drainFor('box');
      expect(refused.conflict, contains('the staged build changed'));
      expect(
        refused.targetId,
        isNull,
        reason: 'the sheet’s target is not the target the host has',
      );
      expect(refused.status?.revision, 5);

      await model.startDrain('box');
      expect(
        box.posts,
        hasLength(1),
        reason: 'another action waits for a fresh selection',
      );

      model.selectDrainTarget('box', 'pair-b');
      box.answerStatus = 200;
      box.answer = {
        'drain': _drainStatus(
          instance: 'daemon-a',
          revision: 6,
          targetId: 'pair-b',
        ),
        'error': '',
      };
      await model.startDrain('box');

      expect(box.posts, hasLength(2));
      expect(
        box.posts.last.headers['If-Match'],
        '5',
        reason: 'the revision displayed after the conflict',
      );
      expect(model.drainFor('box').conflict, isNull);
    },
  );

  test('a reload reads an operation another device started', () async {
    // Nothing in this app asked for it, and this model was built a moment
    // ago: the host is the only place the operation lives.
    final box = _HostBridge(
      _daemonDocument(
        instance: 'daemon-a',
        drain: _drainStatus(
          instance: 'daemon-a',
          phase: 'draining',
          targetId: 'pair-a',
          blockers: [
            {
              'owner': 'project:7f2a',
              'name': 'marshal',
              'running': 2,
              'waiting': 0,
              'detail': 'Waiting for 2 project runs',
            },
          ],
        ),
      ),
    );
    final model = _model({'box': box});
    await model.observeDrain('box');

    final drain = model.drainFor('box');
    expect(drain.action, HostDrainAction.none, reason: 'nobody asked here');
    expect(drain.status?.phase, contract.DrainPhase.drainPhaseDraining);
    expect(drain.pending, isTrue);
    expect(drain.blockers.single.name, 'marshal');
    expect(drain.blockers.single.running, 2);
  });

  test(
    'a pending operation is re-read until it reaches a terminal phase',
    () async {
      final tickers = _Tickers();
      final box = _HostBridge(
        _daemonDocument(
          instance: 'daemon-a',
          drain: _drainStatus(instance: 'daemon-a', phase: 'draining'),
        ),
      );
      final model = _model({'box': box}, tickers: tickers);

      await model.observeDrain('box');
      expect(box.reads, 1);
      expect(tickers.scheduled, 1, reason: 'a drain still running is watched');

      box.document = _daemonDocument(
        instance: 'daemon-a',
        drain: _drainStatus(instance: 'daemon-a', revision: 5, phase: 'active'),
      );
      tickers.ticks.single();
      await pumpEventQueue();

      expect(box.reads, 2);
      expect(model.drainFor('box').pending, isFalse);
      expect(
        tickers.cancelled,
        hasLength(1),
        reason: 'a terminal phase needs no further read',
      );

      model.dispose();
    },
  );

  test('disposing the model cancels the observation', () async {
    final tickers = _Tickers();
    final box = _HostBridge(
      _daemonDocument(
        instance: 'daemon-a',
        drain: _drainStatus(instance: 'daemon-a', phase: 'draining'),
      ),
    );
    final model = _model({'box': box}, tickers: tickers);

    await model.observeDrain('box');
    expect(tickers.scheduled, 1);

    model.dispose();

    expect(tickers.cancelled, hasLength(1));
  });

  test('a read that lands after disposal changes nothing', () async {
    // The case the test above does not reach: the read is still out when the
    // model goes. Applying it would notify a disposed model and arm a poll
    // nothing holds a handle to any more.
    final tickers = _Tickers();
    final box = _HostBridge(
      _daemonDocument(
        instance: 'daemon-a',
        drain: _drainStatus(instance: 'daemon-a', phase: 'draining'),
      ),
    );
    final model = _model({'box': box}, tickers: tickers);

    final held = Completer<void>();
    box.hold = held;
    final read = model.observeDrain('box');

    model.dispose();
    held.complete();
    // A disposed notifier throws when told; nothing may be armed after it.
    await read;

    expect(tickers.scheduled, 0, reason: 'a disposed model watches nothing');
  });

  test('a read still out when its host is removed puts nothing back', () async {
    // `remove` forgets the host, which releases its state and cancels the
    // ticker alive then. A read that was already out must not rebuild one:
    // that state would be polled forever and nothing would dispose it.
    final tickers = _Tickers();
    final box = _HostBridge(
      _daemonDocument(
        instance: 'daemon-a',
        drain: _drainStatus(instance: 'daemon-a', phase: 'draining'),
      ),
    );
    final model = HostsModel(
      () => [_row('box')],
      profiles: _Profiles(),
      drainClient: (_) => box.client,
      drainTimer: tickers.call,
    );

    final held = Completer<void>();
    box.hold = held;
    final read = model.observeDrain('box');

    await model.remove('box');
    held.complete();
    await read;

    expect(
      tickers.scheduled,
      0,
      reason: 'a host that left the fleet is not polled again',
    );
  });

  test(
    'a refusal settles the action even when the read after it fails',
    () async {
      // A 412 is an answer: the request was refused, and nothing is in flight.
      // The read that follows is how the app learns the host's new state, but a
      // host that stopped answering cannot be what keeps "Asking …" on screen
      // and every later action refused.
      final box = _HostBridge(
        _daemonDocument(
          instance: 'daemon-a',
          drain: _drainStatus(
            instance: 'daemon-a',
            revision: 4,
            targetId: 'pair-a',
          ),
        ),
      );
      final model = _model({'box': box});
      await model.observeDrain('box');
      model.selectDrainTarget('box', 'pair-a');

      box.answerStatus = 412;
      box.answer = {'error': 'the staged build changed'};
      // And it stops answering before the follow-up read can settle anything.
      box.offline = const _Lost();

      await model.startDrain('box');

      final refused = model.drainFor('box');
      expect(refused.conflict, contains('the staged build changed'));
      expect(
        refused.action,
        HostDrainAction.none,
        reason: 'a refusal is an answer, not a request still out',
      );
      expect(refused.reachable, isFalse, reason: 'the read after it failed');
      expect(
        refused.status?.revision,
        4,
        reason: 'nothing new was reported, so nothing is claimed',
      );

      // The conflict stands until a fresh selection, and it is what a person
      // reads before asking again.
      model.selectDrainTarget('box', 'pair-a');
      expect(model.drainFor('box').conflict, isNull);
    },
  );

  // Fast restart R5/R8: *Pause running work now* is the operator's ask, sent
  // once with the drain it names, and the row says the operation is pausing
  // until the host itself reports the yield.
  test('a pause sends the drain ID once and says pausing until the host reports it', () async {
    final box = _HostBridge(
      _daemonDocument(
        instance: 'daemon-a',
        drain: _drainStatus(instance: 'daemon-a', operation: 'op-a'),
      ),
    );
    final model = _model({'box': box});
    await model.observeDrain('box');

    expect(model.drainFor('box').pausing, isFalse);
    expect(model.drainFor('box').yielded, isFalse);

    await model.pauseRunningWork('box');

    expect(box.posts, hasLength(1));
    expect(box.posts.single.path, '/api/daemon/update/yield');
    expect(box.posts.single.body, {
      'instanceId': 'daemon-a',
      'drainId': 'op-a',
    });
    // The answer does not carry the yield yet: the row keeps saying so.
    expect(model.drainFor('box').pausing, isTrue);

    // A second press is not a second request while the yield is unconfirmed.
    await model.pauseRunningWork('box');
    expect(box.posts, hasLength(1));

    // The host reports it: the operation is yielding and nothing is pausing.
    box.document = _daemonDocument(
      instance: 'daemon-a',
      drain: {
        ..._drainStatus(instance: 'daemon-a', operation: 'op-a', revision: 5),
        'yield': true,
      },
    );
    await model.observeDrain('box');
    expect(model.drainFor('box').pausing, isFalse);
    expect(model.drainFor('box').yielded, isTrue);

    // And it is not asked again once the host reports it.
    await model.pauseRunningWork('box');
    expect(box.posts, hasLength(1));
  });

  test('a host without Studio drain control is never sent a pause', () async {
    final box = _HostBridge(
      _daemonDocument(
        instance: 'daemon-a',
        capabilities: const ['durableRestartDrain'],
        drain: _drainStatus(instance: 'daemon-a', operation: 'op-a'),
      ),
    );
    final model = _model({'box': box});
    await model.observeDrain('box');

    await model.pauseRunningWork('box');
    expect(box.posts, isEmpty);
    expect(model.drainFor('box').control, HostDrainControl.readOnly);
  });
}
