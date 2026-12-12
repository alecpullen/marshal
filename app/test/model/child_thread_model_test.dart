import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/child_thread_model.dart';
import 'package:marshal_app/src/model/place.dart';
import 'package:marshal_app/src/model/stack_store.dart';

/// A parent transcript with one row that started subagent 7 — a finished
/// `agent.run` call, which is what the agent writes once the child is
/// dispatched — and, while [live], the band's running card for that child.
/// [completion] is the completion that ended it.
///
/// The band is the agent's pinned list of running cards, and it is not in the
/// roots: it is a projection, not a transcript row. `sub:<id>` is how a live
/// child appears in it, and it is the only thing that says the child is still
/// working — the row cannot, because the call returned when the child started.
StackSnapshot parentFixture({WireCompletion? completion, bool live = true}) =>
    StackSnapshot(
      sessionID: 's-1',
      rev: 4,
      roots: const ['turn:1'],
      nodes: [
        WireNode(
          id: 'turn:1',
          kind: 'turn',
          children: ['tool:1', if (completion != null) 'completion:1'],
        ),
        const WireNode(
          id: 'tool:1',
          kind: 'tool',
          parent: 'turn:1',
          tool: WireTool(
            name: 'agent.run',
            display: 'Subagent',
            verb: 'ran',
            subagentID: 7,
            calls: [
              WireCall(
                callID: 'c1',
                target: 'the callers scan',
                summaryLine: 'started as subagent 7',
              ),
            ],
          ),
        ),
        WireNode(
          id: 'band',
          kind: 'band',
          band: WireBand(
            done: 0,
            total: 0,
            entities: live
                ? const [
                    WireBandEntity(
                      ref: 'sub:7',
                      label: '#7 Subagent',
                      detail: 'Reading the callers',
                    ),
                  ]
                : null,
          ),
        ),
        if (completion != null)
          WireNode(
            id: 'completion:1',
            kind: 'completion',
            parent: 'turn:1',
            completion: completion,
          ),
      ],
    );

/// The child's own transcript.
StackSnapshot childFixture() => const StackSnapshot(
  sessionID: 's-1',
  subagentID: 7,
  rev: 1,
  roots: ['step:1'],
  nodes: [
    WireNode(
      id: 'step:1',
      kind: 'step',
      live: true,
      step: WireStep(headline: 'Reading the callers', startedAt: 1000),
    ),
  ],
);

WireCompletion completion({bool failed = false}) => WireCompletion(
  source: 'subagent',
  id: 'sub-7',
  subagentID: 7,
  label: 'Subagent',
  outcome: failed ? 'failed' : 'completed',
  failed: failed,
);

void main() {
  late List<({String message, String requestId})> steers;
  late List<int> cancels;
  late Future<SubagentSteerResult> Function(String, String) steer;
  late Future<SubagentCancelResult> Function() cancel;

  setUp(() {
    steers = [];
    cancels = [];
    steer = (message, requestId) async {
      steers.add((message: message, requestId: requestId));
      return SubagentSteerResult(requestID: requestId, status: 'accepted');
    };
    cancel = () async {
      cancels.add(1);
      return const SubagentCancelResult(cancelled: true);
    };
  });

  ChildThreadModel build({WireCompletion? done}) => ChildThreadModel(
    sessionId: 's-1',
    subagentId: 7,
    parent: StackStore.seeded(parentFixture(completion: done)),
    store: StackStore.seeded(childFixture()),
    steer: (message, requestId) => steer(message, requestId),
    cancel: () => cancel(),
  );

  test('a child no completion names is running, and can be steered', () {
    final model = build();

    // The row that started the child is a finished `agent.run` call: the agent
    // dispatched the child and returned, so the row cannot say the child is
    // live — the band can, and that is what the state reads.
    expect(model.startingRow?.tool?.running, isNull);
    expect(model.state, ChildState.running);
    expect(model.canSteer, isTrue);
    expect(model.stateWords, 'Running');
    // The label is the starting row's own display, so the breadcrumb names
    // the child the way the transcript did.
    expect(model.label, 'Subagent');
  });

  test('a child the band no longer lists is not live', () async {
    // A cancelled parent turn or a bridge restart drops the child from the
    // agent's running cards: Steer and Cancel would be sent to a child nothing
    // is working on (agent control, decision 2).
    final model = ChildThreadModel(
      sessionId: 's-1',
      subagentId: 7,
      parent: StackStore.seeded(parentFixture(live: false)),
      store: StackStore.seeded(childFixture()),
      steer: (message, requestId) => steer(message, requestId),
      cancel: () => cancel(),
    );

    expect(model.state, ChildState.finished);
    expect(model.canSteer, isFalse);
    expect(model.stateWords, 'Finished');

    // Neither control is offered, so neither is sent.
    unawaited(model.sendSteer('try the callers test first'));
    unawaited(model.requestCancel());
    await pumpEventQueue();
    expect(steers, isEmpty);
    expect(cancels, isEmpty);
  });

  test('a child whose transcript no longer carries the band is not live', () {
    final model = ChildThreadModel(
      sessionId: 's-1',
      subagentId: 7,
      parent: StackStore.seeded(
        const StackSnapshot(sessionID: 's-1', rev: 1, roots: [], nodes: []),
      ),
      store: StackStore.seeded(childFixture()),
      steer: (message, requestId) => steer(message, requestId),
      cancel: () => cancel(),
    );

    expect(model.startingRow, isNull);
    expect(model.state, ChildState.finished);
    expect(model.canSteer, isFalse);
  });

  test('a completion ends the child: finishing is not being stopped', () {
    final finished = build(done: completion());
    expect(finished.state, ChildState.finished);
    expect(finished.canSteer, isFalse);
    expect(finished.stateWords, 'Finished');

    final failed = build(done: completion(failed: true));
    expect(failed.state, ChildState.failed);
    expect(failed.stateWords, 'Failed');
  });

  test('a steer is queued, not done', () async {
    final model = build();

    await model.sendSteer('try the callers test first');

    expect(steers, hasLength(1));
    expect(steers.single.message, 'try the callers test first');
    // An acceptance says the queue took it. A screen that said "done" would
    // claim more than the bridge answered.
    expect(model.notice, 'Queued for the subagent');
  });

  test('a lost answer is resent with the same request id', () async {
    var attempt = 0;
    steer = (message, requestId) async {
      steers.add((message: message, requestId: requestId));
      attempt++;
      if (attempt == 1) {
        throw BridgeFailure(
          502,
          '{"error":"the connection went","code":"connection_lost"}',
        );
      }
      return SubagentSteerResult(requestID: requestId, status: 'accepted');
    };
    final model = build();

    await model.sendSteer('check the failing test');
    expect(
      model.notice,
      'The bridge lost the answer. Sending again repeats the same request.',
    );

    await model.sendSteer('check the failing test');
    expect(steers, hasLength(2));
    expect(
      steers.last.requestId,
      steers.first.requestId,
      reason: 'one instruction is one delivery, however it is retried',
    );
    expect(model.notice, 'Queued for the subagent');
  });

  test('cancel shows stopping until the completion arrives', () async {
    final model = build();

    await model.requestCancel();

    expect(cancels, hasLength(1));
    // The acknowledgement is not the end: the child is stopping until its own
    // completion names it.
    expect(model.state, ChildState.stopping);
    expect(model.stateWords, 'Stopping');
    expect(model.canSteer, isFalse);
  });

  test(
    'a cancel the bridge did not accept says the child had finished',
    () async {
      cancel = () async => const SubagentCancelResult(cancelled: false);
      final model = build();

      await model.requestCancel();

      expect(model.state, ChildState.running);
      expect(model.notice, 'The subagent had already finished.');
    },
  );

  test('a finished child offers neither control', () async {
    final model = build(done: completion());

    await model.sendSteer('too late');
    await model.requestCancel();

    expect(steers, isEmpty);
    expect(cancels, isEmpty);
  });

  test('the address names the subagent', () {
    final child = Place.withSubagent(host: 'local', id: 'a-1', subagent: 7);

    expect(formatPlace(child), '/thread/local/a-1?subagent=7');
    final parsed = parsePlace('/thread/local/a-1?subagent=7');
    expect(parsed.subagent, 7);
    expect(parsed, child);
    // A thread with no child in the address is the parent's own place.
    expect(parsePlace('/thread/local/a-1').subagent, isNull);
  });
}
