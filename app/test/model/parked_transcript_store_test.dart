import 'dart:async';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/parked_transcript_store.dart';

StackSnapshot _snapshot({bool rows = true}) => StackSnapshot(
  sessionID: 's-1',
  rev: 1,
  roots: const ['turn:1'],
  nodes: [
    const WireNode(id: 'turn:1', kind: 'turn'),
    if (rows) const WireNode(id: 'msg:1', kind: 'message', parent: 'turn:1'),
  ],
);

/// A stored transcript with the band the bridge recorded: [tasks] as the work
/// plan, [children] as the recorded roster and [extra] as any completion or
/// launch row the stack holds.
StackSnapshot _recorded({
  List<WireTask>? tasks,
  int done = 0,
  int total = 0,
  int rev = 1,
  List<WireChildSummary>? children,
  List<WireNode> extra = const <WireNode>[],
}) => StackSnapshot(
  sessionID: 's-1',
  rev: rev,
  roots: const ['turn:1'],
  nodes: [
    WireNode(
      id: 'turn:1',
      kind: 'turn',
      children: ['msg:1', 'band', for (final node in extra) node.id],
    ),
    const WireNode(id: 'msg:1', kind: 'message', parent: 'turn:1'),
    WireNode(
      id: 'band',
      kind: 'band',
      band: WireBand(
        done: done,
        total: total,
        tasks: tasks,
        children: children,
      ),
    ),
    ...extra,
  ],
);

FactoryWorkerTranscript _parkedAnswer(StackSnapshot stack) =>
    FactoryWorkerTranscript(
      agentID: 'a-1',
      state: 'parked',
      stack: stack,
      readAt: '2026-12-10T09:30:00Z',
    );

FactoryWorkerTranscript _parked({bool rows = true}) => FactoryWorkerTranscript(
  agentID: 'a-1',
  state: 'parked',
  stack: _snapshot(rows: rows),
  readAt: '2026-12-10T09:30:00Z',
);

void main() {
  test(
    'a parked answer is held as a transcript with the time it was read',
    () async {
      final store = ParkedTranscriptStore(() async => _parked());
      expect(store.status, ParkedTranscriptStatus.loading);
      await store.load();
      expect(store.status, ParkedTranscriptStatus.ready);
      expect(store.stack, isNotNull);
      expect(store.readAt, DateTime.utc(2026, 12, 10, 9, 30));
      store.dispose();
    },
  );

  test('a transcript with nothing to draw is empty, not ready', () async {
    final store = ParkedTranscriptStore(() async => _parked(rows: false));
    await store.load();
    expect(store.status, ParkedTranscriptStatus.empty);
    store.dispose();
  });

  test(
    'an unavailable answer keeps the bridge\'s reason and holds nothing',
    () async {
      final store = ParkedTranscriptStore(
        () async => FactoryWorkerTranscript(
          agentID: 'a-1',
          state: 'unavailable',
          reason: 'The worker ran in a container.',
        ),
      );
      await store.load();
      expect(store.status, ParkedTranscriptStatus.unavailable);
      expect(store.reason, 'The worker ran in a container.');
      expect(store.stack, isNull);
      store.dispose();
    },
  );

  test('a live answer hands the worker back to its session read', () async {
    final store = ParkedTranscriptStore(
      () async => FactoryWorkerTranscript(agentID: 'a-1', state: 'live'),
    );
    await store.load();
    expect(store.status, ParkedTranscriptStatus.live);
    store.dispose();
  });

  test(
    'a failed first read is an error; a refused one is unauthorized',
    () async {
      final failing = ParkedTranscriptStore(
        () async => throw BridgeFailure(502, 'bad gateway'),
      );
      await failing.load();
      expect(failing.status, ParkedTranscriptStatus.error);
      expect(failing.reason, isNotEmpty);

      final refused = ParkedTranscriptStore(() async => throw Unauthorized());
      await refused.load();
      expect(refused.status, ParkedTranscriptStatus.unauthorized);

      final unknown = ParkedTranscriptStore(
        () async => throw BridgeFailure(404, 'no factory worker'),
      );
      await unknown.load();
      expect(unknown.status, ParkedTranscriptStatus.unavailable);
      for (final store in [failing, refused, unknown]) {
        store.dispose();
      }
    },
  );

  test('a failed re-read keeps the held transcript, marked stale', () async {
    var calls = 0;
    final store = ParkedTranscriptStore(() async {
      calls++;
      if (calls == 1) return _parked();
      throw BridgeFailure(502, 'bad gateway');
    });
    await store.load();
    final held = store.stack;
    await store.load();
    expect(store.status, ParkedTranscriptStatus.stale);
    expect(store.stack, isNotNull);
    expect(store.reason, isNotEmpty);
    expect(held, isNotNull);
    store.dispose();
  });

  test('a read while one is in flight joins it', () async {
    var calls = 0;
    final store = ParkedTranscriptStore(() async {
      calls++;
      return _parked();
    });
    await Future.wait([store.load(), store.load()]);
    expect(calls, 1);
    store.dispose();
  });

  test('a parked answer with no transcript is unavailable', () async {
    final store = ParkedTranscriptStore(
      () async => FactoryWorkerTranscript(agentID: 'a-2', state: 'parked'),
    );
    await store.load();
    expect(store.status, ParkedTranscriptStatus.unavailable);
    expect(store.reason, 'The bridge sent no transcript.');
    expect(store.stack, isNull);
    store.dispose();
  });

  test('a retargeted read discards the answer for worker A', () async {
    final pendingA = Completer<FactoryWorkerTranscript>();
    final store = ParkedTranscriptStore(() => pendingA.future);
    final loadA = store.load();
    expect(store.status, ParkedTranscriptStatus.loading);

    store.retarget(
      () async => FactoryWorkerTranscript(
        agentID: 'a-2',
        state: 'parked',
        stack: const StackSnapshot(
          sessionID: 's-2',
          rev: 1,
          roots: ['turn:2'],
          nodes: [
            WireNode(id: 'turn:2', kind: 'turn'),
            WireNode(id: 'msg:2', kind: 'message', parent: 'turn:2'),
          ],
        ),
        readAt: '2026-12-10T09:31:00Z',
      ),
    );
    expect(store.status, ParkedTranscriptStatus.loading);
    await store.load();
    expect(store.status, ParkedTranscriptStatus.ready);
    expect(store.stack?.sessionId, 's-2');
    expect(store.readAt, DateTime.utc(2026, 12, 10, 9, 31));

    // Worker A's late answer never replaces worker B's transcript.
    pendingA.complete(_parked());
    await loadA;
    expect(store.stack?.sessionId, 's-2');
    await store.load();
    expect(store.stack?.sessionId, 's-2');
    expect(store.status, ParkedTranscriptStatus.ready);
    expect(store.readAt, DateTime.utc(2026, 12, 10, 9, 31));
    store.dispose();
  });

  test('a retarget after an error clears the old reason', () async {
    final store = ParkedTranscriptStore(
      () async => throw BridgeFailure(502, 'bad gateway'),
    );
    await store.load();
    expect(store.status, ParkedTranscriptStatus.error);
    expect(store.reason, isNotEmpty);

    store.retarget(() async => _parked());
    expect(store.status, ParkedTranscriptStatus.loading);
    expect(store.reason, isEmpty);
    await store.load();
    expect(store.status, ParkedTranscriptStatus.ready);
    store.dispose();
  });

  group('historical overview', () {
    test(
      'a held transcript projects one historical projection per read',
      () async {
        final store = ParkedTranscriptStore(
          () async => _parkedAnswer(
            _recorded(
              tasks: const [
                WireTask(content: 'Read the callers', status: 'completed'),
                WireTask(content: 'Fix the caller', status: 'in_progress'),
                WireTask(content: 'Write the tests', status: 'pending'),
              ],
              done: 1,
              total: 3,
            ),
          ),
        );
        expect(store.overview, isNull);
        await store.load();
        final overview = store.overview;
        expect(overview, isNotNull);
        expect(overview!.historical, isTrue);
        expect(overview.done, 1);
        expect(overview.total, 3);
        expect(
          overview.active,
          'Fix the caller',
          reason: 'the unfinished step stays readable on reopen',
        );
        expect(
          store.overview,
          same(overview),
          reason: 'a parked transcript does not move',
        );
        store.dispose();
      },
    );

    test('a recorded running child is historical, never running now', () async {
      final store = ParkedTranscriptStore(
        () async => _parkedAnswer(
          _recorded(
            children: const [
              WireChildSummary(
                id: 7,
                status: 'running',
                label: 'Scout',
                headline: 'Reading the callers',
                drillable: true,
              ),
            ],
          ),
        ),
      );
      await store.load();
      final child = store.overview!.children.single;
      expect(child.status, 'unknown');
      expect(child.running, isFalse);
      expect(
        child.drillable,
        isFalse,
        reason: 'a parked transcript drills into nothing',
      );
      expect(child.headline, 'Reading the callers');
      expect(store.overview!.runningCount, 0);
      store.dispose();
    });

    test(
      'a completion keeps its retained report and recorded timing',
      () async {
        final store = ParkedTranscriptStore(
          () async => _parkedAnswer(
            _recorded(
              extra: const [
                WireNode(
                  id: 'tool:7',
                  kind: 'tool',
                  completion: WireCompletion(
                    source: 'subagent',
                    id: 'c-7',
                    subagentID: 7,
                    label: 'Scout',
                    outcome: 'done',
                    startedAt: 1000,
                    endedAt: 3500,
                    durationMs: 2500,
                    report: 'Found two callers.',
                  ),
                ),
              ],
            ),
          ),
        );
        await store.load();
        final child = store.overview!.children.single;
        expect(child.status, 'done');
        expect(child.report, 'Found two callers.');
        expect(child.elapsed, const Duration(milliseconds: 2500));
        expect(child.startedAt, isNotNull);
        store.dispose();
      },
    );

    test('a dropped transcript takes its overview with it', () async {
      var calls = 0;
      final store = ParkedTranscriptStore(() async {
        calls++;
        if (calls == 1) {
          return _parkedAnswer(
            _recorded(
              tasks: const [WireTask(content: 'One', status: 'pending')],
              total: 1,
            ),
          );
        }
        throw BridgeFailure(404, 'no factory worker');
      });
      await store.load();
      expect(store.overview, isNotNull);
      await store.load();
      expect(store.status, ParkedTranscriptStatus.unavailable);
      expect(store.overview, isNull);
      expect(store.stack, isNull);
      store.dispose();
    });

    test('a new snapshot replaces the overview held before', () async {
      var calls = 0;
      final store = ParkedTranscriptStore(() async {
        calls++;
        return _parkedAnswer(
          _recorded(
            rev: calls,
            tasks: [
              const WireTask(content: 'Read the callers', status: 'completed'),
              if (calls == 1) const WireTask(content: 'Fix', status: 'pending'),
            ],
            done: 1,
            total: calls == 1 ? 2 : 1,
          ),
        );
      });
      await store.load();
      expect(store.overview!.total, 2);
      await store.load();
      expect(store.overview!.total, 1);
      expect(store.overview!.done, 1);
      store.dispose();
    });
  });
}
