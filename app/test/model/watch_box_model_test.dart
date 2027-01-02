import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart'
    show sendCodeTurnInFlight;
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/marshal_watch_model.dart';
import 'package:marshal_app/src/model/watch_box_model.dart';

import '../support/marshal_screens.dart';

MarshalUpdate _update(String id, Duration age, String text) => MarshalUpdate(
  id: id,
  at: marshalNow.subtract(age).toUtc().toIso8601String(),
  cause: 'changes',
  text: text,
);

void main() {
  ({
    WatchBoxModel box,
    MarshalWatchModel watch,
    List<String> asked,
    List<PromptRequest> prompts,
    List<SteerRequest> steers,
    void Function(MarshalWatch) setWatch,
  })
  hosted({
    MarshalWatch? Function()? initial,
    Future<void> Function(String session, PromptRequest request)? prompt,
    Future<void> Function(String session, SteerRequest request)? steer,
    Future<void> Function(String decision, String option)? answer,
    Map<String, String>? kept,
    bool noSession = false,
  }) {
    var current = initial?.call() ?? marshalWatch();
    final asked = <String>[];
    final prompts = <PromptRequest>[];
    final steers = <SteerRequest>[];
    final watch = MarshalWatchModel(
      host: 'local',
      routes: MarshalWatchRoutes(
        home: () async {
          asked.add('home');
          if (noSession) {
            return MarshalHome(
              task: CoordinatorTask(
                id: 'primary',
                sessionID: '',
                title: 'Marshal',
                status: CoordinatorTaskStatus.coordinatorTaskOpen,
                revision: 1,
                projects: const [],
                createdAt: marshalNow.toIso8601String(),
                updatedAt: marshalNow.toIso8601String(),
              ),
              agent: CoordinatorAgentState.coordinatorAgentRunning,
            );
          }
          return marshalHome();
        },
        watch: () async {
          asked.add('watch');
          return current;
        },
        answer: (decision, option) async {
          asked.add('answer $decision $option');
          await answer?.call(decision, option);
        },
        setPaused: (_) async {},
        drop: (_) async {},
      ),
      read: (key) => kept?[key],
      save: (key, value) => kept?[key] = value,
      now: () => marshalNow,
    );
    addTearDown(watch.dispose);
    final box = WatchBoxModel(
      watch: watch,
      prompt: (session, request) async {
        prompts.add(request);
        await prompt?.call(session, request);
      },
      steer: (session, request) async {
        steers.add(request);
        await steer?.call(session, request);
      },
      read: (key) => kept?[key],
      write: (key, value) => kept?[key] = value,
    );
    addTearDown(box.dispose);
    return (
      box: box,
      watch: watch,
      asked: asked,
      prompts: prompts,
      steers: steers,
      // Replaces what the next watch read answers.
      setWatch: (MarshalWatch next) => current = next,
    );
  }

  test(
    'lists the newest three updates that have words, newest first',
    () async {
      final host = hosted(
        initial: () => marshalWatch(
          updates: [
            _update('u-1', const Duration(minutes: 1), 'First'),
            _update('u-2', const Duration(minutes: 2), ''),
            _update('u-3', const Duration(minutes: 3), 'Third'),
            _update('u-4', const Duration(minutes: 4), 'Fourth'),
            _update('u-5', const Duration(minutes: 5), 'Fifth'),
          ],
        ),
      );
      await host.watch.refresh();
      expect(
        [for (final each in host.box.updates) each.text],
        ['First', 'Third', 'Fourth'],
      );
    },
  );

  test('answers the oldest open decision', () async {
    final done = <String>[];
    final host = hosted(
      initial: () => marshalWatch(
        decisions: [
          marshalDecision(id: 'd-1', age: const Duration(minutes: 10)),
          marshalDecision(id: 'd-2', age: const Duration(minutes: 4)),
        ],
      ),
      answer: (decision, option) async => done.add('$decision $option'),
    );
    await host.watch.refresh();
    expect(host.box.question?.id, 'd-1');
    await host.box.answer('merge');
    expect(done, ['d-1 merge']);
  });

  test(
    'a sent message becomes sent, clears the draft, and its reply shows',
    () async {
      late WatchBoxModel box;
      late void Function(MarshalWatch) setWatch;
      final host = hosted(
        prompt: (session, request) async {
          expect(session, 'coord-primary');
          setWatch(
            marshalWatch(
              reply: MarshalReply(
                requestID: request.requestID!,
                text: 'Understood. I will do that.',
                at: marshalNow.toIso8601String(),
              ),
            ),
          );
        },
      );
      box = host.box;
      setWatch = host.setWatch;
      await host.watch.refresh();
      box.draft = 'Search filters first';
      await box.send();
      await host.watch.refresh();
      expect(box.sent, 'Search filters first');
      expect(box.draft, '');
      expect(box.reply, 'Understood. I will do that.');
      expect(box.failure, isNull);
    },
  );

  test('a reply to an older message is not shown', () async {
    late void Function(MarshalWatch) setWatch;
    final host = hosted(
      prompt: (session, request) async {
        setWatch(
          marshalWatch(
            reply: MarshalReply(
              requestID: 'someone-else',
              text: 'An older answer.',
              at: marshalNow.toIso8601String(),
            ),
          ),
        );
      },
    );
    setWatch = host.setWatch;
    await host.watch.refresh();
    host.box.draft = 'Hello';
    await host.box.send();
    await host.watch.refresh();
    expect(host.box.sent, 'Hello');
    expect(host.box.reply, isNull);
  });

  test('a busy session is steered and the next update answers it', () async {
    late void Function(MarshalWatch) setWatch;
    final host = hosted(
      initial: () => marshalWatch(
        updates: [_update('u-old', const Duration(minutes: 10), 'Earlier')],
      ),
      prompt: (session, request) async {
        throw BridgeFailure(
          409,
          'The session is running a turn.',
          code: sendCodeTurnInFlight,
        );
      },
      steer: (session, request) async {
        expect(session, 'coord-primary');
        expect(request.text, 'Stop after this review');
      },
    );
    setWatch = host.setWatch;
    await host.watch.refresh();
    host.box.draft = 'Stop after this review';
    await host.box.send();
    expect(host.prompts.single.text, 'Stop after this review');
    expect(host.steers.single.text, 'Stop after this review');
    expect(host.box.sent, 'Stop after this review');
    expect(host.box.reply, isNull);

    setWatch(
      marshalWatch(
        reply: MarshalReply(
          requestID: host.steers.single.requestID ?? '',
          text: 'Not this answer.',
          at: marshalNow.toIso8601String(),
        ),
        updates: [
          _update('u-old', const Duration(minutes: 10), 'Earlier'),
          _update('u-new', const Duration(minutes: 1), 'Stopped after review.'),
        ],
      ),
    );
    await host.watch.refresh();
    expect(host.box.reply, 'Stopped after review.');
  });

  test(
    'a steer answers with the first new update, including one in flight',
    () async {
      late void Function(MarshalWatch) setWatch;
      final host = hosted(
        initial: () => marshalWatch(
          updates: [
            _update('u-old', const Duration(minutes: 10), 'Earlier'),
            MarshalUpdate(
              id: 'u-running',
              at: marshalNow
                  .subtract(const Duration(seconds: 30))
                  .toUtc()
                  .toIso8601String(),
              cause: 'changes',
              text: '',
            ),
          ],
        ),
        prompt: (session, request) async {
          throw BridgeFailure(
            409,
            'The session is running a turn.',
            code: sendCodeTurnInFlight,
          );
        },
        steer: (session, request) async {},
      );
      setWatch = host.setWatch;
      await host.watch.refresh();
      host.box.draft = 'Stop after this review';
      await host.box.send();
      expect(host.box.reply, isNull);

      // The running update gets its words, then another update arrives.
      setWatch(
        marshalWatch(
          updates: [
            _update('u-old', const Duration(minutes: 10), 'Earlier'),
            MarshalUpdate(
              id: 'u-running',
              at: marshalNow
                  .subtract(const Duration(seconds: 30))
                  .toUtc()
                  .toIso8601String(),
              cause: 'changes',
              text: 'Stopped after review.',
            ),
            _update('u-later', const Duration(seconds: 5), 'Next update.'),
          ],
        ),
      );
      await host.watch.refresh();
      expect(host.box.reply, 'Stopped after review.');
    },
  );

  test('a 409 that is not a turn in flight is not steered', () async {
    final host = hosted(
      prompt: (session, request) async {
        throw BridgeFailure(409, 'The message was refused.', code: 'refused');
      },
      steer: (session, request) async {
        fail('A refused message must not be steered.');
      },
    );
    await host.watch.refresh();
    host.box.draft = 'Hello';
    await host.box.send();
    expect(host.box.failure, isNotNull);
    expect(host.box.draft, 'Hello');
    expect(host.box.sent, isNull);
  });

  test('a failed send keeps the draft and says why', () async {
    final host = hosted(
      prompt: (session, request) async {
        throw BridgeFailure(400, 'The message was refused.');
      },
    );
    await host.watch.refresh();
    host.box.draft = 'Keep me';
    await host.box.send();
    expect(host.box.draft, 'Keep me');
    expect(host.box.sent, isNull);
    expect(host.box.failure, 'The message was refused.');
  });

  test('with no session a send fails in words', () async {
    final host = hosted(noSession: true);
    await host.watch.refresh();
    host.box.draft = 'Hello';
    await host.box.send();
    expect(host.box.failure, 'Factory watch is not running.');
    expect(host.box.draft, 'Hello');
    expect(host.prompts, isEmpty);
  });

  test('open and closed are remembered', () async {
    final kept = <String, String>{};
    var host = hosted(kept: kept);
    expect(host.box.open, isFalse, reason: 'closed on a fresh device');
    host.box.toggle();
    expect(host.box.open, isTrue);
    expect(kept[WatchBoxModel.openKey('local')], '1');

    host = hosted(kept: kept);
    expect(host.box.open, isTrue);
    host.box.toggle();
    expect(host.box.open, isFalse);
    expect(kept[WatchBoxModel.openKey('local')], '0');
  });
}
