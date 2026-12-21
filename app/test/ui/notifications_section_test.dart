import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/notifications_model.dart';

import '../support/fake_push.dart';

import 'package:marshal_app/src/ui/kit/kit.dart';
import 'package:marshal_app/src/ui/settings/notifications_section.dart';

/// A transport that answers canned routes and records what was asked, so a
/// test can read the exact write a screen made.
class Scripted implements Transport {
  Scripted(this.replies);

  /// Keyed as `METHOD /path`.
  final Map<String, Response> replies;
  final requests = <Request>[];

  @override
  Future<Response> send(Request request) async {
    requests.add(request);
    return replies['${request.method} ${request.path}'] ??
        Response(status: 404, body: jsonEncode({'error': 'no canned route'}));
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}

Response configReply(List<Map<String, Object?>> webhooks, {int revision = 4}) =>
    Response(
      status: 200,
      body: jsonEncode({'webhooks': webhooks, 'revision': revision}),
    );

Map<String, Object?> hook(
  String id,
  String url, {
  List<String> events = const ['needs_you'],
  String? secretRef,
}) => {'id': id, 'url': url, 'events': events, 'secretRef': ?secretRef};

/// The body of the last write to [path].
NotifyConfig writtenTo(Scripted transport, String method, String path) {
  for (final request in transport.requests.reversed) {
    if (request.method == method && request.path == path) {
      return request.body! as NotifyConfig;
    }
  }
  throw StateError('no $method $path was written');
}

void main() {
  /// [matching] within the open detail, not the row behind it — both draw the
  /// same words.
  Finder inSheet(Finder matching) =>
      find.descendant(of: find.byType(Sheet).last, matching: matching);

  Future<void> pump(WidgetTester tester, Widget screen) async {
    tester.view.physicalSize = const Size(1300, 1000);
    tester.view.devicePixelRatio = 1;
    addTearDown(tester.view.reset);
    await tester.pumpWidget(
      EmberApp(brightness: Brightness.light, home: screen),
    );
    await tester.pumpAndSettle();
  }

  testWidgets('a destination is added with the revision the screen read', (
    tester,
  ) async {
    final transport = Scripted({
      'GET /api/notifications': configReply([
        hook('w1', 'https://hooks.example/one'),
      ], revision: 4),
      'GET /api/secrets': const Response(status: 200, body: '{"refs":[]}'),
      'PUT /api/notifications': configReply([
        hook('w1', 'https://hooks.example/one'),
        hook('w2', 'https://hooks.example/two'),
      ], revision: 5),
    });
    final model = NotificationsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, NotificationsSection(model: model));
    await tester.tap(find.text('Add a destination'));
    await tester.pumpAndSettle();

    // The detail's one text field is the destination's address.
    await tester.enterText(
      find.byType(EditableText),
      'https://hooks.example/two',
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save'));
    await tester.pumpAndSettle();

    final written = writtenTo(transport, 'PUT', '/api/notifications');
    expect(
      written.revision,
      4,
      reason:
          'the write names the revision the screen read, so it is conditional',
    );
    expect(written.webhooks, hasLength(2));
    expect(written.webhooks.last.url, 'https://hooks.example/two');
    // The list is what the bridge answered: the new destination is there.
    expect(find.text('https://hooks.example/two'), findsOneWidget);
    expect(model.items, hasLength(2));
  });

  testWidgets('an event filter is toggled by the detail and written', (
    tester,
  ) async {
    final transport = Scripted({
      'GET /api/notifications': configReply([
        hook('w1', 'https://hooks.example/one', events: ['needs_you']),
      ]),
      'GET /api/secrets': const Response(status: 200, body: '{"refs":[]}'),
      'PUT /api/notifications': configReply([
        hook('w1', 'https://hooks.example/one', events: ['budget']),
      ]),
    });
    final model = NotificationsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, NotificationsSection(model: model));
    await tester.tap(find.text('https://hooks.example/one'));
    await tester.pumpAndSettle();

    // Budget on, Needs you off: only what the destination names is posted.
    await tester.tap(inSheet(find.text('Budget cap')));
    await tester.pumpAndSettle();
    await tester.tap(inSheet(find.text('Needs you')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save'));
    await tester.pumpAndSettle();

    final written = writtenTo(transport, 'PUT', '/api/notifications');
    expect(written.webhooks.single.events, ['budget']);
  });

  testWidgets('a signing secret shows only whether it is configured', (
    tester,
  ) async {
    final transport = Scripted({
      'GET /api/notifications': configReply([
        hook(
          'w1',
          'https://hooks.example/one',
          secretRef: 'vault:notify/signing',
        ),
      ]),
      'GET /api/secrets': const Response(
        status: 200,
        body: '{"refs":["vault:notify/signing"]}',
      ),
    });
    final model = NotificationsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, NotificationsSection(model: model));
    await tester.tap(find.text('https://hooks.example/one'));
    await tester.pumpAndSettle();

    expect(inSheet(find.text('Signing secret configured')), findsOneWidget);
    expect(
      inSheet(find.textContaining('A value is configured at this reference')),
      findsOneWidget,
    );
    // The value itself has no route out of the bridge, so none is on screen.
    expect(find.textContaining('hunter2'), findsNothing);
  });

  testWidgets('a reference with no value reads missing, never configured', (
    tester,
  ) async {
    final transport = Scripted({
      'GET /api/notifications': configReply([
        hook('w1', 'https://hooks.example/one', secretRef: 'vault:notify/gone'),
      ]),
      'GET /api/secrets': const Response(status: 200, body: '{"refs":[]}'),
    });
    final model = NotificationsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, NotificationsSection(model: model));
    await tester.tap(find.text('https://hooks.example/one'));
    await tester.pumpAndSettle();

    expect(inSheet(find.text('No value at that reference')), findsOneWidget);
    expect(find.text('Signing secret configured'), findsNothing);
    expect(
      inSheet(find.textContaining('nothing is sent here until one is')),
      findsOneWidget,
    );
  });

  testWidgets('a stale save offers a reload and keeps the edit', (
    tester,
  ) async {
    final transport = Scripted({
      'GET /api/notifications': configReply([
        hook('w1', 'https://hooks.example/one'),
      ], revision: 2),
      'GET /api/secrets': const Response(status: 200, body: '{"refs":[]}'),
      'PUT /api/notifications': Response(
        status: 409,
        body: jsonEncode({
          'error': 'the notification list changed since it was read',
        }),
      ),
    });
    final model = NotificationsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, NotificationsSection(model: model));
    await tester.tap(find.text('https://hooks.example/one'));
    await tester.pumpAndSettle();
    await tester.enterText(
      find.byType(EditableText),
      'https://hooks.example/edited',
    );
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save'));
    await tester.pumpAndSettle();

    // The bridge's own words, and the way out: reload what is there now.
    expect(find.textContaining('changed since it was read'), findsWidgets);
    expect(find.text('Reload'), findsOneWidget);
    expect(model.saveState.name, 'stale');
  });

  testWidgets('a failed test target never reads as delivered', (tester) async {
    final model = NotificationsModel.fixture(
      webhooks: const [
        NotifyWebhook(id: 'w1', url: 'https://hooks.example/one', events: []),
      ],
      test: const NotifyTestResult(
        sent: 1,
        id: 'test-1',
        targets: [
          NotifyTestTarget(
            webhookID: 'w1',
            state: NotifyTestState.notifyTestFailed,
            detail: 'the receiver answered 502',
          ),
        ],
      ),
    );
    addTearDown(model.dispose);

    await pump(tester, NotificationsSection(model: model));

    expect(find.text('Failed'), findsWidgets);
    expect(find.textContaining('the receiver answered 502'), findsWidgets);
    expect(find.textContaining('delivered'), findsNothing);
  });

  testWidgets('removing a destination confirms before it writes', (
    tester,
  ) async {
    final transport = Scripted({
      'GET /api/notifications': configReply([
        hook('w1', 'https://hooks.example/one'),
        hook('w2', 'https://hooks.example/two'),
      ]),
      'GET /api/secrets': const Response(status: 200, body: '{"refs":[]}'),
      'PUT /api/notifications': configReply([
        hook('w2', 'https://hooks.example/two'),
      ]),
    });
    final model = NotificationsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, NotificationsSection(model: model));
    await tester.tap(find.text('https://hooks.example/one'));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Remove destination…'));
    await tester.pumpAndSettle();

    // Nothing is written until the removal is confirmed.
    expect(
      transport.requests.where((request) => request.method == 'PUT'),
      isEmpty,
    );
    expect(find.text('Remove this destination?'), findsOneWidget);

    await tester.tap(find.text('Remove it'));
    await tester.pumpAndSettle();

    final written = writtenTo(transport, 'PUT', '/api/notifications');
    expect(written.webhooks, hasLength(1));
    expect(written.webhooks.single.id, 'w2');
    expect(model.items, hasLength(1));
  });

  group('this device', () {
    Response pushConfigReply({
      bool available = true,
      String? reason,
      List<Map<String, Object?>> devices = const [],
    }) => Response(
      status: 200,
      body: jsonEncode({
        'available': available,
        'reason': ?reason,
        'applicationServerKey': 'application-key',
        'devices': devices,
        'revision': 1,
      }),
    );

    testWidgets('a ready device offers the one enable action and writes it', (
      tester,
    ) async {
      final push = FakePush();
      final transport = Scripted({
        'GET /api/notifications': configReply([]),
        'GET /api/secrets': const Response(status: 200, body: '{"refs":[]}'),
        'GET /api/push': pushConfigReply(
          devices: [
            {
              'id': 'd1',
              'name': 'phone',
              'events': ['needs_you'],
            },
          ],
        ),
        'POST /api/push/subscriptions': Response(
          status: 200,
          body: jsonEncode({
            'id': 'd1',
            'name': 'phone',
            'events': ['needs_you'],
          }),
        ),
      });
      final model = NotificationsModel(
        BridgeClient(transport),
        push: push,
        host: 'strix',
      );
      addTearDown(model.dispose);
      await model.load();

      await pump(tester, NotificationsSection(model: model));
      expect(
        find.textContaining('Notifications are off on this device'),
        findsOneWidget,
      );

      await tester.enterText(find.byType(EditableText).first, 'phone');
      await tester.pumpAndSettle();
      await tester.tap(find.text('Enable notifications on this device'));
      await tester.pumpAndSettle();

      final written =
          transport.requests
                  .lastWhere(
                    (request) =>
                        request.method == 'POST' &&
                        request.path == '/api/push/subscriptions',
                  )
                  .body
              as PushRegistration;
      expect(written.name, 'phone');
      expect(written.subscription.endpoint, isNotEmpty);
      expect(push.deviceId('strix'), 'd1');
    });

    testWidgets('an iOS tab is told to add the app to the Home Screen', (
      tester,
    ) async {
      final push = FakePush(support: PushSupport.needsInstall);
      final transport = Scripted({
        'GET /api/notifications': configReply([]),
        'GET /api/secrets': const Response(status: 200, body: '{"refs":[]}'),
        'GET /api/push': pushConfigReply(),
      });
      final model = NotificationsModel(BridgeClient(transport), push: push);
      addTearDown(model.dispose);
      await model.load();

      await pump(tester, NotificationsSection(model: model));
      expect(find.textContaining('Add to Home Screen'), findsOneWidget);
      // No enable action: a control that cannot work is not offered.
      expect(
        find.textContaining('Enable notifications on this device'),
        findsNothing,
      );
    });

    testWidgets('a phone with no distributor names ntfy and offers nothing', (
      tester,
    ) async {
      final push = FakePush(
        support: PushSupport.needsDistributor,
        platform: PushPlatform.phone,
      );
      final transport = Scripted({
        'GET /api/notifications': configReply([]),
        'GET /api/secrets': const Response(status: 200, body: '{"refs":[]}'),
        'GET /api/push': pushConfigReply(),
      });
      final model = NotificationsModel(
        BridgeClient(transport),
        push: push,
        host: 'strix',
      );
      addTearDown(model.dispose);
      await model.load();

      await pump(tester, NotificationsSection(model: model));
      expect(
        find.textContaining('No UnifiedPush distributor is installed'),
        findsOneWidget,
      );
      expect(find.textContaining('ntfy'), findsWidgets);
      // No enable action: nothing can work until a distributor is installed.
      expect(
        find.textContaining('Enable notifications on this device'),
        findsNothing,
      );
    });

    testWidgets('a phone names this phone as subscribed, not a browser', (
      tester,
    ) async {
      final push = FakePush(platform: PushPlatform.phone)
        ..rememberDeviceId('strix', 'd1');
      final transport = Scripted({
        'GET /api/notifications': configReply([]),
        'GET /api/secrets': const Response(status: 200, body: '{"refs":[]}'),
        'GET /api/push': pushConfigReply(
          devices: [
            {
              'id': 'd1',
              'name': 'phone',
              'events': ['needs_you'],
            },
          ],
        ),
      });
      final model = NotificationsModel(
        BridgeClient(transport),
        push: push,
        host: 'strix',
      );
      addTearDown(model.dispose);
      await model.load();

      await pump(tester, NotificationsSection(model: model));
      expect(
        find.textContaining('This phone is subscribed as phone'),
        findsOneWidget,
      );
    });

    testWidgets('a refused permission says so and offers another try', (
      tester,
    ) async {
      final push = FakePush();
      final transport = Scripted({
        'GET /api/notifications': configReply([]),
        'GET /api/secrets': const Response(status: 200, body: '{"refs":[]}'),
        'GET /api/push': pushConfigReply(),
        'POST /api/push/subscriptions': const Response(
          status: 404,
          body: '{"error":"no canned route"}',
        ),
      });
      final model = NotificationsModel(BridgeClient(transport), push: push);
      addTearDown(model.dispose);
      await model.load();
      push.answer = PushPermission.denied;
      await model.enableThisDevice('phone');

      await pump(tester, NotificationsSection(model: model));
      expect(
        find.textContaining('The browser refused notifications'),
        findsWidgets,
      );
      // The failed action never registered anything.
      expect(
        transport.requests.where(
          (request) =>
              request.method == 'POST' &&
              request.path == '/api/push/subscriptions',
        ),
        isEmpty,
      );
    });
  });

  testWidgets('a url refusal is drawn beside the address', (tester) async {
    final transport = Scripted({
      'GET /api/notifications': configReply([
        hook('w1', 'https://hooks.example/one'),
      ]),
      'GET /api/secrets': const Response(status: 200, body: '{"refs":[]}'),
      'PUT /api/notifications': const Response(
        status: 400,
        body:
            '{"error":"bridge: invalid notification config: webhook 1: url '
            'must be an http or https URL"}',
      ),
    });
    final model = NotificationsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, NotificationsSection(model: model));
    await tester.tap(find.text('https://hooks.example/one'));
    await tester.pumpAndSettle();
    // An edit, so Save is offered; the canned answer refuses it.
    await tester.tap(inSheet(find.text('Budget cap')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save'));
    await tester.pumpAndSettle();

    // Once, under the URL field it names — not in the block above the whole
    // edit.
    final refusal = find.textContaining('url must be an http or https URL');
    expect(refusal, findsOneWidget);
    final at = tester.getTopLeft(refusal).dy;
    expect(at, greaterThan(tester.getTopLeft(inSheet(find.text('URL'))).dy));
    expect(at, lessThan(tester.getTopLeft(inSheet(find.text('Events'))).dy));
  });

  testWidgets('an event refusal is drawn beside the events', (tester) async {
    final transport = Scripted({
      'GET /api/notifications': configReply([
        hook('w1', 'https://hooks.example/one'),
      ]),
      'GET /api/secrets': const Response(status: 200, body: '{"refs":[]}'),
      'PUT /api/notifications': const Response(
        status: 400,
        body:
            '{"error":"bridge: invalid notification config: webhook 1: '
            'unknown event \\"nope\\""}',
      ),
    });
    final model = NotificationsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    await pump(tester, NotificationsSection(model: model));
    await tester.tap(find.text('https://hooks.example/one'));
    await tester.pumpAndSettle();
    // An edit, so Save is offered; the canned answer refuses it.
    await tester.tap(inSheet(find.text('Budget cap')));
    await tester.pumpAndSettle();
    await tester.tap(find.text('Save'));
    await tester.pumpAndSettle();

    final refusal = find.textContaining('unknown event');
    expect(refusal, findsOneWidget);
    // Under the events it names, above the note that follows them.
    final at = tester.getTopLeft(refusal).dy;
    expect(at, greaterThan(tester.getTopLeft(inSheet(find.text('Events'))).dy));
    expect(
      at,
      lessThan(
        tester
            .getTopLeft(
              inSheet(find.textContaining('Only the events that are on')),
            )
            .dy,
      ),
    );
  });
}
