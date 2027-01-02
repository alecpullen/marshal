import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart'
    show Credential, NotifyWebhook, SecretWrite, SecretsStatus;
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/secrets_model.dart';
import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/settings/secrets_section.dart';

/// A transport that answers canned routes and records what was asked.
class _Scripted implements Transport {
  _Scripted(this._replies);

  final Map<String, Response> _replies;
  final requests = <Request>[];

  @override
  Future<Response> send(Request request) async {
    requests.add(request);
    return _replies['${request.method} ${request.path}'] ??
        Response(status: 404, body: jsonEncode({'error': 'no canned route'}));
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}

/// Settings' Secrets section (F7 decision 7): a value is written and never
/// rendered, because no route answers one back.
void main() {
  const ref = 'vault:forge/github-token';
  const value = 'ghp-never-rendered';

  testWidgets('a secret value is never rendered', (tester) async {
    final transport = _Scripted({
      'GET /api/secrets/status': const Response(
        status: 200,
        body: '{"backend":"local","healthy":true}',
      ),
      'GET /api/secrets': Response(
        status: 200,
        body: jsonEncode({
          'refs': [ref],
        }),
      ),
      'GET /api/credentials': const Response(status: 200, body: '[]'),
      'PUT /api/secrets/forge/github-token': const Response(
        status: 204,
        body: '',
      ),
    });
    final model = SecretsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    tester.view.physicalSize = const Size(1200, 1000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SecretsSection(model: model),
      ),
    );

    // The reference is listed with where it is used, and no value anywhere.
    expect(find.text(ref), findsOneWidget);
    expect(find.text('Not used by a credential'), findsOneWidget);
    expect(find.text('Stored'), findsOneWidget);

    await tester.tap(find.text(ref));
    await tester.pumpAndSettle();
    await tester.enterText(find.byType(EditableText), value);
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save'));
    await tester.pumpAndSettle();

    final puts = [
      for (final request in transport.requests)
        if (request.method == 'PUT') request,
    ];
    expect(puts, hasLength(1));
    expect(puts.single.path, '/api/secrets/forge/github-token');
    expect((puts.single.body! as SecretWrite).value, value);

    // Written, and never shown again: not on the row, not in a detail, not in
    // the model.
    expect(find.textContaining(value), findsNothing);
    expect(find.text('Just saved'), findsOneWidget);
    for (final row in model.items) {
      expect(row.value.contains(value), isFalse);
      expect(row.description.contains(value), isFalse);
    }
  });

  testWidgets('deleting a secret confirms, then deletes it', (tester) async {
    final transport = _Scripted({
      'GET /api/secrets/status': const Response(
        status: 200,
        body: '{"backend":"local","healthy":true}',
      ),
      'GET /api/secrets': Response(
        status: 200,
        body: jsonEncode({
          'refs': [ref],
        }),
      ),
      'GET /api/credentials': const Response(status: 200, body: '[]'),
      'GET /api/notifications': const Response(
        status: 200,
        body: '{"webhooks":[],"revision":1}',
      ),
      'DELETE /api/secrets/forge/github-token': const Response(
        status: 204,
        body: '',
      ),
    });
    final model = SecretsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    tester.view.physicalSize = const Size(1200, 1000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SecretsSection(model: model),
      ),
    );

    await tester.tap(find.text(ref));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Delete…'));
    await tester.pumpAndSettle();

    // Nothing is deleted until the confirmation is answered.
    expect(
      transport.requests.where((request) => request.method == 'DELETE'),
      isEmpty,
    );
    expect(
      find.textContaining(
        'Anything that signs or signs in with it stops working.',
      ),
      findsOneWidget,
    );

    await tester.tap(find.text('Delete it'));
    await tester.pumpAndSettle();

    expect(
      transport.requests.where(
        (request) =>
            request.method == 'DELETE' &&
            request.path == '/api/secrets/forge/github-token',
      ),
      hasLength(1),
    );
    expect(model.items.where((row) => row.ref == ref), isEmpty);
  });

  testWidgets('a secret says what names it before it is deleted', (
    tester,
  ) async {
    final model = SecretsModel.fixture(
      refs: const [ref],
      credentials: const [
        Credential(id: 'deploy', kind: 'vault', ref: ref, set: true),
      ],
      webhooks: const [
        NotifyWebhook(
          id: 'w1',
          url: 'https://hooks.example/one',
          secretRef: ref,
          events: ['needs_you'],
        ),
      ],
    );
    addTearDown(model.dispose);

    tester.view.physicalSize = const Size(1200, 1000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SecretsSection(model: model),
      ),
    );

    await tester.tap(find.text(ref));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Delete…'));
    await tester.pumpAndSettle();

    expect(find.textContaining('credential deploy'), findsWidgets);
    expect(
      find.textContaining('the webhook to https://hooks.example/one'),
      findsOneWidget,
    );
  });

  testWidgets('a destination saved since startup is named before deletion', (
    tester,
  ) async {
    // The sections read once at construction. A webhook saved in
    // Notifications later in the same session is a user of the secret the
    // person is about to delete, and must appear in the loss words.
    final replies = <String, Response>{
      'GET /api/secrets/status': const Response(
        status: 200,
        body: '{"backend":"local","healthy":true}',
      ),
      'GET /api/secrets': Response(
        status: 200,
        body: jsonEncode({
          'refs': [ref],
        }),
      ),
      'GET /api/credentials': const Response(status: 200, body: '[]'),
      'GET /api/notifications': const Response(
        status: 200,
        body: '{"webhooks":[],"revision":1}',
      ),
    };
    final transport = _Scripted(replies);
    final model = SecretsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    // At startup nothing named the secret.
    final row = model.items.firstWhere((item) => item.ref == ref);
    expect(model.usersOf(row), isEmpty);

    // Later in the session, Notifications saves a webhook naming it.
    replies['GET /api/notifications'] = Response(
      status: 200,
      body: jsonEncode({
        'webhooks': [
          {
            'id': 'w2',
            'url': 'https://hooks.example/later',
            'events': ['needs_you'],
            'secretRef': ref,
          },
        ],
        'revision': 2,
      }),
    );

    tester.view.physicalSize = const Size(1200, 1000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SecretsSection(model: model),
      ),
    );

    await tester.tap(find.text(ref));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Delete…'));
    await tester.pumpAndSettle();

    expect(
      find.textContaining('the webhook to https://hooks.example/later'),
      findsOneWidget,
    );
  });

  testWidgets('a stored secret does not read as a fault', (tester) async {
    final model = SecretsModel.fixture(refs: const [ref]);
    addTearDown(model.dispose);

    tester.view.physicalSize = const Size(1200, 1000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SecretsSection(model: model),
      ),
    );

    expect(
      find.text('Values can be replaced, never read back'),
      findsOneWidget,
    );
    expect(find.text('Stored'), findsOneWidget);
    expect(find.text('Value not readable'), findsNothing);
    expect(find.text('Not used by a credential'), findsOneWidget);
  });

  testWidgets('a read-only backend offers no delete', (tester) async {
    // The environment backend names itself `env` and refuses a delete
    // (web/bridge/secrets.go), so there is nothing for the button to do.
    final model = SecretsModel.fixture(
      status: const SecretsStatus(backend: 'env', healthy: true),
      refs: const [ref],
    );
    addTearDown(model.dispose);

    tester.view.physicalSize = const Size(1200, 1000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(
        brightness: Brightness.light,
        home: SecretsSection(model: model),
      ),
    );

    await tester.tap(find.text(ref));
    await tester.pumpAndSettle();

    expect(find.text('Delete…'), findsNothing);
    expect(find.textContaining('This backend is read-only'), findsOneWidget);
  });
}
