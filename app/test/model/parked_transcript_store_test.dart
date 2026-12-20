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
}
