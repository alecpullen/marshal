import 'dart:async';

import 'package:flutter/foundation.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/event_stream.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/stack_store.dart';
import 'package:marshal_app/src/model/transcript_warmer.dart';

/// A transport the stores here never reach: they read through their own seams.
class _Unused implements Transport {
  @override
  Future<Response> send(Request request) async => throw StateError('unused');

  @override
  Stream<String> lines(Request request) => throw StateError('unused');
}

/// A session stream that says nothing.
class _Silent extends EventStream {
  _Silent() : super(_Unused(), '/api/events');

  final _state = ValueNotifier<StreamState>(StreamState.connecting);

  @override
  Stream<StreamEvent> get events => const Stream.empty();

  @override
  Stream<void> get gaps => const Stream.empty();

  @override
  ValueListenable<StreamState> get state => _state;

  @override
  void start() {}

  @override
  void stop() {}
}

/// A one-message tree.
StackSnapshot _tree(String sessionId) => StackSnapshot(
  sessionID: sessionId,
  rev: 1,
  roots: const ['turn:1'],
  nodes: const [
    WireNode(id: 'turn:1', kind: 'turn', children: ['msg:1']),
    WireNode(
      id: 'msg:1',
      kind: 'message',
      parent: 'turn:1',
      message: WireMessage(role: 'user', content: 'Bring back the saved rows.'),
    ),
  ],
);

void main() {
  test('an idle conversation is read from what is saved', () async {
    final cache = StackCache();
    var stackCalls = 0;
    final warmer = TranscriptWarmer(
      cache: cache,
      saved: (host, sessionId) async => SavedTranscript(
        sessionID: sessionId,
        state: 'saved',
        stack: _tree(sessionId),
      ),
      stack: (host, sessionId) async {
        stackCalls++;
        return const StackRead();
      },
    );

    await warmer.warm('h', 's-1');

    expect(stackCalls, 0, reason: 'a saved answer is never followed live');
    expect(cache.holds('h', 's-1'), isTrue);

    final store = StackStore(
      BridgeClient(_Unused()),
      's-1',
      cache: cache,
      host: 'h',
      events: _Silent.new,
      reader: (_, _, _) => Completer<StackRead>().future,
    );
    store.start();
    await Future<void>.delayed(Duration.zero);
    expect(store.roots, ['turn:1']);
    expect(store.node('msg:1'), isNotNull);
    store.dispose();
  });

  test('a running one is read live, only after saved said so', () async {
    final cache = StackCache();
    final log = <String>[];
    final warmer = TranscriptWarmer(
      cache: cache,
      saved: (host, sessionId) async {
        log.add('saved');
        return SavedTranscript(sessionID: sessionId, state: 'live');
      },
      stack: (host, sessionId) async {
        log.add('stack');
        return StackRead(snapshot: _tree(sessionId), etag: '"v1"');
      },
    );

    await warmer.warm('h', 's-1');

    expect(log, ['saved', 'stack']);
    expect(cache.holds('h', 's-1'), isTrue);
  });

  test('one that is held is not read', () async {
    final cache = StackCache()..keep('h', 's-1', _tree('s-1'));
    var reads = 0;
    final warmer = TranscriptWarmer(
      cache: cache,
      saved: (host, sessionId) async {
        reads++;
        return SavedTranscript(
          sessionID: sessionId,
          state: 'saved',
          stack: _tree(sessionId),
        );
      },
      stack: (host, sessionId) async {
        reads++;
        return const StackRead();
      },
    );

    await warmer.warm('h', 's-1');

    expect(reads, 0);
  });

  test('one try in thirty seconds', () async {
    var now = DateTime.utc(2026, 12, 26, 10);
    var reads = 0;
    final cache = StackCache();
    final warmer = TranscriptWarmer(
      cache: cache,
      now: () => now,
      saved: (host, sessionId) async {
        reads++;
        return SavedTranscript(
          sessionID: sessionId,
          state: 'unavailable',
          reason: 'the agent has no saved session',
        );
      },
      stack: (host, sessionId) async => const StackRead(),
    );

    await warmer.warm('h', 's-1');
    expect(reads, 1);
    await warmer.warm('h', 's-1');
    expect(reads, 1, reason: 'the same transcript is left alone for a while');

    now = now.add(const Duration(seconds: 31));
    await warmer.warm('h', 's-1');
    expect(reads, 2);
  });

  test('a failure is quiet', () async {
    final cache = StackCache();
    final warmer = TranscriptWarmer(
      cache: cache,
      saved: (host, sessionId) async => throw StateError('down'),
      stack: (host, sessionId) async => throw StateError('down'),
    );

    await warmer.warm('h', 's-1');

    expect(cache.holds('h', 's-1'), isFalse);
  });

  test('a store opened after shows it at once', () async {
    final cache = StackCache();
    final warmer = TranscriptWarmer(
      cache: cache,
      saved: (host, sessionId) async => SavedTranscript(
        sessionID: sessionId,
        state: 'saved',
        stack: _tree(sessionId),
      ),
      stack: (host, sessionId) async => const StackRead(),
    );
    await warmer.warm('h', 's-1');

    final store = StackStore(
      BridgeClient(_Unused()),
      's-1',
      cache: cache,
      host: 'h',
      events: _Silent.new,
      reader: (_, _, _) => Completer<StackRead>().future,
    );
    store.start();
    await Future<void>.delayed(Duration.zero);

    expect(store.status, StackStatus.ready);
    expect(store.roots, ['turn:1']);
    expect(store.node('msg:1'), isNotNull);
    store.dispose();
  });
}
