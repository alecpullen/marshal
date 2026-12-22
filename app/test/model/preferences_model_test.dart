import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/preferences_model.dart';

/// A transport that answers canned routes, so a test reads the exact request
/// the model made.
class _Scripted implements Transport {
  _Scripted(this.replies);

  final Map<String, Response Function()> replies;
  final requests = <Request>[];

  @override
  Future<Response> send(Request request) async {
    requests.add(request);
    final reply = replies['${request.method} ${request.path}'];
    if (reply == null) {
      return Response(
        status: 404,
        body: jsonEncode({'error': 'no canned route'}),
      );
    }
    return reply();
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}

Map<String, Object?> _entry() => {
  'id': 'p-1',
  'state': 'pending',
  'origin': 'reflection',
  'text': 'Prefer terse answers',
  'originalText': 'Prefer terse answers',
  'rationale': 'user asked and the test passed',
  'revision': 1,
  'createdAt': '2026-11-17T03:00:00Z',
  'updatedAt': '2026-11-17T03:05:00Z',
};

void main() {
  test('a stale revision marks the model stale and keeps the list', () async {
    var listReply = Response(
      status: 200,
      body: jsonEncode({
        'entries': [_entry()],
      }),
    );
    final transport = _Scripted({
      'GET /api/library/preferences': () => listReply,
      'POST /api/library/preferences/p-1/approve': () => Response(
        status: 409,
        body: jsonEncode({'error': 'preference revision is stale'}),
      ),
    });
    final model = PreferencesModel(
      client: BridgeClient(transport),
      project: '/home/u/marshal',
    );
    await model.load();
    expect(model.entries, hasLength(1));
    expect(model.stale, isFalse);

    await model.approve(model.pending.first, 'Prefer terse answers');
    expect(model.stale, isTrue);
    expect(model.entries, hasLength(1), reason: 'the list is kept');
    expect(model.error, contains('stale'));

    listReply = Response(
      status: 200,
      body: jsonEncode({
        'entries': [_entry()],
      }),
    );
    await model.load();
    expect(model.stale, isFalse);
    expect(model.error, isNull);
  });

  test('a manual create asks the bridge with no model call', () async {
    final transport = _Scripted({
      'GET /api/library/preferences': () =>
          Response(status: 200, body: jsonEncode({'entries': <Object?>[]})),
      'POST /api/library/preferences': () => Response(
        status: 200,
        body: jsonEncode({
          'entry': {
            ..._entry(),
            'id': 'a-1',
            'state': 'active',
            'origin': 'manual',
          },
          'created': true,
          'covered': false,
        }),
      ),
    });
    final model = PreferencesModel(
      client: BridgeClient(transport),
      project: '/home/u/marshal',
    );
    await model.create('Prefer terse answers');
    final post = transport.requests.firstWhere(
      (r) => r.method == 'POST' && r.path == '/api/library/preferences',
    );
    expect(post.body, {'text': 'Prefer terse answers'});
    expect(model.entries, hasLength(1));
    expect(model.entries.first.origin, 'manual');
  });
}
