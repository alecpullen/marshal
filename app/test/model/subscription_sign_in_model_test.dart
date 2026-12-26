import 'dart:async';
import 'dart:convert';

import 'package:fake_async/fake_async.dart';
import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/subscription_sign_in_model.dart';

/// A transport that answers the sign-in routes from a callback and records
/// every request.
class _SignInTransport implements Transport {
  _SignInTransport(this.answer);

  Object Function(Request request) answer;
  final requests = <Request>[];

  @override
  Future<Response> send(Request request) async {
    requests.add(request);
    final value = answer(request);
    if (value is int) {
      return Response(
        status: value,
        body: jsonEncode({'error': 'the host did not answer'}),
      );
    }
    return Response(status: 200, body: jsonEncode(value));
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}

/// A transport whose POST waits for [pending] before answering, then answers
/// DELETE as signed out and GET as waiting.
class _PendingStartTransport implements Transport {
  _PendingStartTransport(this.pending);

  final Future<Object?> pending;
  final requests = <Request>[];

  @override
  Future<Response> send(Request request) async {
    requests.add(request);
    if (request.method == 'POST') {
      final value = await pending;
      return Response(status: 200, body: jsonEncode(value));
    }
    if (request.method == 'DELETE') {
      return Response(
        status: 200,
        body: jsonEncode({'state': 'out', 'kept': 'file'}),
      );
    }
    return Response(
      status: 200,
      body: jsonEncode({
        'state': 'waiting',
        'url': 'https://auth.openai.com/codex/device',
        'code': 'ABCD-EFGH',
        'expiresAt': DateTime.utc(2026, 12, 26, 10, 15).toIso8601String(),
        'kept': 'file',
      }),
    );
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}

Map<String, dynamic> _waiting({
  String code = 'ABCD-EFGH',
  required String expiresAt,
}) => {
  'state': 'waiting',
  'url': 'https://auth.openai.com/codex/device',
  'code': code,
  'expiresAt': expiresAt,
  'kept': 'file',
};

Map<String, dynamic> _signedIn() => {
  'state': 'in',
  'kept': 'file',
  'plan': 'plus',
};

void main() {
  final at = DateTime.utc(2026, 12, 26, 10);
  final expires = at.add(const Duration(minutes: 15)).toIso8601String();

  test('a code is followed until it is approved', () {
    fakeAsync((async) {
      var reads = 0;
      final transport = _SignInTransport((request) {
        if (request.method == 'POST') {
          return _waiting(expiresAt: expires);
        }
        if (request.method == 'DELETE') {
          return {'state': 'out', 'kept': 'file'};
        }
        reads++;
        return reads < 2 ? _waiting(expiresAt: expires) : _signedIn();
      });
      final model = SubscriptionSignInModel(
        BridgeClient(transport),
        name: 'codex-sub',
        now: () => at,
      );
      addTearDown(model.dispose);
      var notified = 0;
      model.addListener(() => notified++);

      unawaited(model.start());
      async.flushMicrotasks();
      expect(model.signIn!.code, 'ABCD-EFGH');
      expect(model.left, const Duration(minutes: 15));

      async.elapse(const Duration(seconds: 2));
      expect(model.signIn!.state, 'waiting');

      async.elapse(const Duration(seconds: 2));
      expect(model.signIn!.state, 'in');
      expect(model.signIn!.plan, 'plus');
      expect(model.left, isNull);
      expect(notified, greaterThan(0));

      // Once approved it stops asking.
      final readsAtRest = reads;
      async.elapse(const Duration(seconds: 10));
      expect(reads, readsAtRest);
    });
  });

  test('a lost read keeps the code', () {
    fakeAsync((async) {
      var reads = 0;
      final transport = _SignInTransport((request) {
        if (request.method == 'POST') {
          return _waiting(expiresAt: expires);
        }
        reads++;
        if (reads == 1) return 500;
        return _waiting(expiresAt: expires);
      });
      final model = SubscriptionSignInModel(
        BridgeClient(transport),
        name: 'codex-sub',
        now: () => at,
      );
      addTearDown(model.dispose);
      model.addListener(() {});

      unawaited(model.start());
      async.flushMicrotasks();
      expect(model.signIn!.code, 'ABCD-EFGH');

      async.elapse(const Duration(seconds: 2));
      expect(model.signIn!.code, 'ABCD-EFGH');
      expect(model.failure, isNotNull);

      async.elapse(const Duration(seconds: 2));
      expect(model.signIn!.code, 'ABCD-EFGH');
      expect(model.failure, isNull);
    });
  });

  test('closing ends a waiting sign-in', () {
    fakeAsync((async) {
      final transport = _SignInTransport((request) {
        if (request.method == 'POST') {
          return _waiting(expiresAt: expires);
        }
        if (request.method == 'DELETE') {
          return {'state': 'out', 'kept': 'file'};
        }
        return _waiting(expiresAt: expires);
      });
      final model = SubscriptionSignInModel(
        BridgeClient(transport),
        name: 'codex-sub',
        now: () => at,
      );
      model.addListener(() {});
      unawaited(model.start());
      async.flushMicrotasks();
      expect(model.signIn!.state, 'waiting');

      model.dispose();
      async.flushMicrotasks();

      final deletes = transport.requests.where((r) => r.method == 'DELETE');
      expect(deletes, hasLength(1));
      expect(deletes.single.path, '/api/models/providers/codex-sub/sign-in');
    });
  });

  test('closing after it was approved does not sign out', () {
    fakeAsync((async) {
      final transport = _SignInTransport((request) {
        if (request.method == 'POST') {
          return _waiting(expiresAt: expires);
        }
        if (request.method == 'GET') return _signedIn();
        return {'state': 'out', 'kept': 'file'};
      });
      final model = SubscriptionSignInModel(
        BridgeClient(transport),
        name: 'codex-sub',
        now: () => at,
      );
      model.addListener(() {});
      unawaited(model.start());
      async.flushMicrotasks();
      async.elapse(const Duration(seconds: 2));
      expect(model.signIn!.state, 'in');

      model.dispose();
      async.flushMicrotasks();

      expect(transport.requests.where((r) => r.method == 'DELETE'), isEmpty);
    });
  });

  test('closing while a start is in flight ends a waiting sign-in', () {
    fakeAsync((async) {
      final pending = Completer<Object?>();
      final transport = _PendingStartTransport(pending.future);
      final model = SubscriptionSignInModel(
        BridgeClient(transport),
        name: 'codex-sub',
        now: () => at,
      );
      model.addListener(() {});
      unawaited(model.start());
      async.flushMicrotasks();
      expect(model.signIn, isNull);
      expect(transport.requests.single.method, 'POST');

      // The sheet closes before the host has a code.
      model.dispose();
      pending.complete(_waiting(expiresAt: expires));
      async.flushMicrotasks();
      async.flushMicrotasks();

      final deletes = transport.requests.where((r) => r.method == 'DELETE');
      expect(deletes, hasLength(1));
      expect(deletes.single.path, '/api/models/providers/codex-sub/sign-in');
    });
  });

  test('cancelling while a start is in flight ends the waiting sign-in', () {
    fakeAsync((async) {
      final pending = Completer<Object?>();
      final transport = _PendingStartTransport(pending.future);
      final model = SubscriptionSignInModel(
        BridgeClient(transport),
        name: 'codex-sub',
        now: () => at,
      );
      addTearDown(model.dispose);
      model.addListener(() {});
      unawaited(model.start());
      async.flushMicrotasks();

      unawaited(model.cancel());
      async.flushMicrotasks();
      expect(
        transport.requests.where((r) => r.method == 'DELETE'),
        isEmpty,
        reason: 'nothing is waiting on the host yet',
      );

      pending.complete(_waiting(expiresAt: expires));
      async.flushMicrotasks();
      async.flushMicrotasks();

      expect(
        transport.requests.where((r) => r.method == 'DELETE'),
        hasLength(1),
      );
      expect(model.signIn!.state, 'out');
    });
  });

  test('the time left never goes below zero', () {
    final model = SubscriptionSignInModel.fixture(
      signIn: ProviderSignIn(
        state: 'waiting',
        code: 'ABCD-EFGH',
        expiresAt: at.subtract(const Duration(minutes: 5)).toIso8601String(),
      ),
      now: () => at,
    );
    addTearDown(model.dispose);
    expect(model.left, Duration.zero);
  });

  test('a new code replaces one that ran out', () {
    fakeAsync((async) {
      var starts = 0;
      final transport = _SignInTransport((request) {
        if (request.method == 'POST') {
          starts++;
          return _waiting(
            code: starts == 1 ? 'OLD-CODE' : 'NEW-CODE',
            expiresAt: expires,
          );
        }
        if (request.method == 'GET') {
          return {
            'state': 'failed',
            'reason': 'expired',
            'message': 'The sign-in code ran out',
            'kept': 'file',
          };
        }
        return {'state': 'out', 'kept': 'file'};
      });
      final model = SubscriptionSignInModel(
        BridgeClient(transport),
        name: 'codex-sub',
        now: () => at,
      );
      addTearDown(model.dispose);
      model.addListener(() {});

      unawaited(model.start());
      async.flushMicrotasks();
      expect(model.signIn!.code, 'OLD-CODE');

      async.elapse(const Duration(seconds: 2));
      expect(model.signIn!.state, 'failed');

      unawaited(model.start());
      async.flushMicrotasks();
      expect(model.signIn!.code, 'NEW-CODE');
      expect(model.signIn!.state, 'waiting');
      expect(starts, 2);
    });
  });
}
