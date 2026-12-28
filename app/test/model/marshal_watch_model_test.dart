import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/host.dart' show HostReach, HostRegistry;
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/fleet_store.dart';
import 'package:marshal_app/src/model/marshal_watch_model.dart';
import 'package:marshal_app/src/model/place.dart';

import '../support/marshal_screens.dart';

/// Marshal's watch as the page reads it (marshal-always-on MA-4, task 1): the
/// state each answer leaves the page in, and that a press never acts on facts
/// that could have moved.
void main() {
  /// A host that answers [home] and [watch], counting what it was asked.
  ({MarshalWatchModel model, List<String> asked}) hosted({
    FutureOr<MarshalHome> Function()? home,
    FutureOr<MarshalWatch> Function()? watch,
    Future<void> Function(String decision, String option)? answer,
    Future<void> Function(bool paused)? setPaused,
    Future<void> Function(String id)? drop,
    Map<String, String>? kept,
    FleetStore? fleet,
  }) {
    final asked = <String>[];
    final model = MarshalWatchModel(
      host: 'local',
      fleet: fleet,
      routes: MarshalWatchRoutes(
        home: () async {
          asked.add('home');
          return await (home ?? marshalHome)();
        },
        watch: () async {
          asked.add('watch');
          return await (watch ?? marshalWatch)();
        },
        answer: (decision, option) async {
          asked.add('answer $decision $option');
          await answer?.call(decision, option);
        },
        setPaused: (paused) async {
          asked.add('paused $paused');
          await setPaused?.call(paused);
        },
        drop: (id) async {
          asked.add('drop $id');
          await drop?.call(id);
        },
      ),
      read: (key) => kept?[key],
      save: (key, value) => kept?[key] = value,
      now: () => marshalNow,
    );
    addTearDown(model.dispose);
    return (model: model, asked: asked);
  }

  Never refuse(int status, [String words = 'no']) =>
      throw BridgeFailure(status, words);

  group('the page is', () {
    test('loading until the home answers', () async {
      final gate = Completer<MarshalHome>();
      final host = hosted(home: () => gate.future);
      expect(host.model.state, MarshalPageState.loading);
      final read = host.model.refresh();
      expect(host.model.state, MarshalPageState.loading);
      gate.complete(marshalHome());
      await read;
      expect(host.model.state, MarshalPageState.watching);
      expect(host.model.statusSentence, 'Watching · checked 2m ago');
    });

    test('loading while the agent starts, and asked again soon', () async {
      final host = hosted(
        home: () =>
            marshalHome(agent: CoordinatorAgentState.coordinatorAgentStarting),
      );
      await host.model.refresh();
      expect(host.model.state, MarshalPageState.loading);
      expect(host.model.statusSentence, 'Starting');
    });

    test('first use when nothing was said and nothing is followed', () async {
      final host = hosted(
        watch: () => marshalWatch(
          decisions: const [],
          commitments: const [],
          updates: const [],
        ),
      );
      host.model.conversation(running: false, empty: true);
      await host.model.refresh();
      expect(host.model.state, MarshalPageState.firstUse);
      host.model.conversation(running: false, empty: false);
      expect(host.model.state, MarshalPageState.watching);
    });

    test('working while a turn runs', () async {
      final host = hosted();
      await host.model.refresh();
      host.model.conversation(running: true, empty: false);
      expect(host.model.state, MarshalPageState.working);
      expect(host.model.statusSentence, 'Working · checked 2m ago');
    });

    test('paused, saying what is held', () async {
      final host = hosted(watch: () => marshalWatch(paused: true, held: 3));
      await host.model.refresh();
      expect(host.model.state, MarshalPageState.paused);
      expect(host.model.statusSentence, 'Watching paused · 3 changes held');
    });

    test('not running when the agent failed, with the cause', () async {
      final host = hosted(
        home: () => marshalHome(
          agent: CoordinatorAgentState.coordinatorAgentFailed,
          detail: 'No model is set.',
        ),
      );
      await host.model.refresh();
      expect(host.model.state, MarshalPageState.notRunning);
      expect(host.model.notRunningBecause, 'No model is set.');
    });

    for (final status in const [404, 501]) {
      test('not running on a daemon that answers $status, and not asked '
          'again', () async {
        final host = hosted(home: () => refuse(status));
        await host.model.refresh();
        expect(host.model.state, MarshalPageState.notRunning);
        expect(host.model.unsupported, isTrue);
        expect(
          host.model.notRunningBecause,
          "This daemon can't run Marshal yet. Update it, then try again.",
        );
        await Future<void>.delayed(const Duration(milliseconds: 50));
        expect(host.asked, ['home'], reason: 'nothing retries by itself');
      });
    }

    test('not running on a build that wired no routes', () {
      final model = MarshalWatchModel(host: 'local');
      addTearDown(model.dispose);
      expect(model.state, MarshalPageState.notRunning);
      expect(model.unsupported, isTrue);
    });

    test('a conversation without the watch while that arrives later', () async {
      final host = hosted(watch: () => refuse(501));
      await host.model.refresh();
      expect(host.model.state, MarshalPageState.watching);
      expect(host.model.statusSentence, "Ready · this daemon can't watch yet");
      expect(host.model.canPause, isFalse);
    });

    test('unreachable when nothing answered', () async {
      final host = hosted(home: () => throw const BridgeUnreachable('gone'));
      await host.model.refresh();
      expect(host.model.state, MarshalPageState.unreachable);
      expect(host.model.statusSentence, 'Host unreachable');
    });

    test('stale when a later read is refused, keeping what it held', () async {
      var reads = 0;
      final host = hosted(
        watch: () => ++reads == 1 ? marshalWatch() : refuse(500),
      );
      await host.model.refresh();
      await host.model.refresh();
      expect(host.model.state, MarshalPageState.stale);
      expect(host.model.openDecisions, hasLength(1));
      expect(host.model.openDecisions.single.canAnswer, isFalse);
    });

    test('signed out when the proxy refuses', () async {
      final host = hosted(home: () => refuse(401));
      await host.model.refresh();
      expect(host.model.state, MarshalPageState.unauthorized);
    });
  });

  group('a decision', () {
    test('is sending until the read shows it settled', () async {
      final gate = Completer<void>();
      var settled = false;
      final host = hosted(
        watch: () => marshalWatch(
          decisions: [
            marshalDecision(
              status: settled
                  ? MarshalDecisionStatus.marshalDecisionAnswered
                  : MarshalDecisionStatus.marshalDecisionOpen,
              answer: settled ? 'merge' : null,
            ),
          ],
        ),
        answer: (_, _) => gate.future,
      );
      await host.model.refresh();
      final press = host.model.answer('d-689', 'merge');
      expect(host.model.openDecisions.single.sending, 'merge');
      // A second press while the first is in flight sends nothing.
      await host.model.answer('d-689', 'later');
      settled = true;
      gate.complete();
      await press;
      expect(host.model.openDecisions, isEmpty);
      expect(host.model.decisions.single.settled, 'Merged #689');
      expect(host.asked.where((a) => a.startsWith('answer')), [
        'answer d-689 merge',
      ]);
    });

    test('keeps the bridge’s words when it refuses, and is offered '
        'again', () async {
      final host = hosted(
        answer: (_, _) async => refuse(409, 'A check is still running.'),
      );
      await host.model.refresh();
      await host.model.answer('d-689', 'merge');
      final decision = host.model.openDecisions.single;
      expect(decision.refusal, 'A check is still running.');
      expect(decision.canAnswer, isTrue);
      expect(host.asked.last, 'watch', reason: 'the facts are read again');
    });

    test('that lapsed is not pressed and says why', () async {
      final host = hosted(
        watch: () => marshalWatch(
          decisions: [
            marshalDecision(
              status: MarshalDecisionStatus.marshalDecisionSuperseded,
              detail: '#688 went back to draft',
            ),
          ],
        ),
      );
      await host.model.refresh();
      expect(
        host.model.decisions.single.settled,
        'Superseded: #688 went back to draft',
      );
      await host.model.answer('d-689', 'merge');
      expect(host.asked.where((a) => a.startsWith('answer')), isEmpty);
    });

    test('is not pressed while the host is unreachable', () async {
      var up = true;
      final host = hosted(
        home: () => up ? marshalHome() : throw const BridgeUnreachable('gone'),
      );
      await host.model.refresh();
      up = false;
      await host.model.refresh();
      expect(host.model.openDecisions.single.blocked, isNotNull);
      await host.model.answer('d-689', 'merge');
      expect(host.asked.where((a) => a.startsWith('answer')), isEmpty);
    });

    test('is not answered by opening an item', () async {
      final host = hosted();
      await host.model.refresh();
      await host.model.answer('d-689', 'read');
      expect(host.asked.where((a) => a.startsWith('answer')), isEmpty);
    });

    test('puts the recommended option first', () async {
      final host = hosted(
        watch: () => marshalWatch(
          decisions: [
            marshalDecision(
              options: const [
                MarshalDecisionOption(
                  id: 'later',
                  label: 'Not yet',
                  reply: '.',
                ),
                MarshalDecisionOption(
                  id: 'merge',
                  label: 'Merge it',
                  reply: '.',
                ),
              ],
            ),
          ],
        ),
      );
      await host.model.refresh();
      final options = host.model.openDecisions.single.options;
      expect(options.first.id, 'merge');
      expect(options.first.recommended, isTrue);
    });
  });

  group('an update', () {
    test('is one only when the watch lists its id', () async {
      final host = hosted();
      await host.model.refresh();
      expect(
        host.model.updateFor('[marshal-update u-2]\nwhat moved'),
        isNotNull,
      );
      // A person can type the prefix. It is still their message.
      expect(host.model.updateFor('[marshal-update mine] hello'), isNull);
      expect(host.model.updateFor('what about [marshal-update u-2]?'), isNull);
    });

    test('is new only since the last visit', () async {
      final kept = <String, String>{};
      final first = hosted(kept: kept);
      await first.model.refresh();
      expect(first.model.firstUnseen, isNull, reason: 'there was no last time');
      first.model.markSeen(marshalNow.subtract(const Duration(hours: 1)));

      final second = hosted(kept: kept);
      await second.model.refresh();
      final rule = second.model.firstUnseen;
      expect(rule, isNotNull);
      second.model.markSeen(marshalNow);
      expect(second.model.firstUnseen, rule, reason: 'the rule holds still');
    });
  });

  test('quiet is one line, and singular when it is one', () async {
    final host = hosted(
      watch: () => marshalWatch(quiet: const Duration(minutes: 93), checks: 5),
    );
    await host.model.refresh();
    expect(host.model.quietLine, 'Quiet since 14:14 · 5 checks');
    final once = hosted(
      watch: () => marshalWatch(quiet: const Duration(minutes: 93), checks: 1),
    );
    await once.model.refresh();
    expect(once.model.quietLine, 'Quiet since 14:14 · 1 check');
  });

  test('numbers link only to pull requests this host knows', () {
    final model = MarshalWatchModel.seeded(
      host: 'local',
      now: () => marshalNow,
      pulls: const {689: 'i-settle'},
    );
    addTearDown(model.dispose);
    expect(
      model.linkNumbers('#689 waits, #12 does not, `#689` is code, [#689](/x)'),
      '[#689](#689) waits, #12 does not, `#689` is code, [#689](/x)',
    );
    expect(model.placeFor('#689'), Place.floorWithItem('local', 'i-settle'));
    expect(model.placeFor('#12'), isNull);
    expect(
      model.placeFor('/floor?item=i-9'),
      Place.floorWithItem('local', 'i-9'),
    );
    expect(model.placeFor('https://example.com/page'), isNull);
    expect(model.placeFor('/not/a/place/here'), isNull);
  });

  test('what is dropped is asked for once and refused in words', () async {
    final host = hosted(drop: (_) async => refuse(500, 'It could not stop.'));
    await host.model.refresh();
    await host.model.dropCommitment('c-speed');
    final row = host.model.commitments.firstWhere((c) => c.id == 'c-speed');
    expect(row.failure, 'It could not stop.');
    expect(row.dropping, isFalse);
    expect(host.asked.where((a) => a == 'drop c-speed'), hasLength(1));
  });

  test('pausing reads the watch again', () async {
    var paused = false;
    final host = hosted(
      watch: () => marshalWatch(paused: paused),
      setPaused: (value) async => paused = value,
    );
    await host.model.refresh();
    await host.model.setPaused(true);
    expect(host.model.paused, isTrue);
  });

  test('a host that goes stale then unreachable tells the page', () async {
    final fleet = _ReachStore();
    final host = hosted(fleet: fleet);
    await host.model.refresh();
    expect(host.model.hostDown, isFalse);

    var told = 0;
    host.model.addListener(() => told++);
    // The host stops answering: stale first, then unreachable. Both keep
    // `live` false, so only reach's second step changes what the page says.
    fleet.setReach(HostReach.stale);
    expect(host.model.hostDown, isFalse);
    final before = told;
    fleet.setReach(HostReach.unreachable);
    expect(host.model.hostDown, isTrue);
    expect(
      told,
      greaterThan(before),
      reason: 'the page is told when the host stops answering',
    );
  });
}

/// A fleet store whose host reach a test moves by hand.
class _ReachStore extends FleetStore {
  _ReachStore() : super(HostRegistry(discovery: () async => const []));

  HostReach _reach = HostReach.live;

  @override
  HostReach reach(String host) => _reach;

  void setReach(HostReach value) {
    _reach = value;
    notifyListeners();
  }
}
