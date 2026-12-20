import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/fleet_store.dart' show describeFailure;
import 'package:marshal_app/src/model/notifications_model.dart';
import 'package:marshal_app/src/model/section_model.dart';

import '../support/fake_push.dart';

/// A transport that answers canned routes and records what was asked, so a
/// test can read the exact request a save made.
class Scripted implements Transport {
  Scripted(this.replies);

  /// Keyed as `METHOD /path`; a `*` method matches any.
  final Map<String, Response> replies;
  final requests = <Request>[];

  @override
  Future<Response> send(Request request) async {
    requests.add(request);
    return replies['${request.method} ${request.path}'] ??
        replies['* ${request.path}'] ??
        Response(status: 404, body: jsonEncode({'error': 'no canned route'}));
  }

  @override
  Stream<String> lines(Request request) => const Stream.empty();
}

/// The body of the last request to [path], decoded.
Object? bodyOf(Scripted transport, String method, String path) {
  for (final request in transport.requests.reversed) {
    if (request.method == method && request.path == path) {
      return request.body == null ? null : jsonDecode(jsonEncode(request.body));
    }
  }
  return null;
}

Response configReply(List<Map<String, Object?>> webhooks, {int revision = 7}) =>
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

void main() {
  test('reads the list, its revision and the configured secrets', () async {
    final transport = Scripted({
      'GET /api/notifications': configReply([
        hook(
          'w1',
          'https://hooks.example/one',
          events: ['needs_you', 'budget'],
          secretRef: 'vault:notify/signing',
        ),
        hook('w2', 'https://hooks.example/two'),
      ]),
      'GET /api/secrets': Response(
        status: 200,
        body: jsonEncode({
          'refs': ['vault:notify/signing'],
        }),
      ),
    });
    final model = NotificationsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    expect(model.error, isNull);
    expect(model.items, hasLength(2));
    expect(model.items.first.url, 'https://hooks.example/one');
    expect(model.items.first.events, ['needs_you', 'budget']);
    expect(model.items.first.secret, NotifySecretState.configured);
    expect(model.items.last.secret, NotifySecretState.unsigned);
    // Only whether a secret is configured is ever asked for.
    expect(model.items.first.secretRef, 'vault:notify/signing');
  });

  test(
    'a reference the backend does not hold reads missing, not configured',
    () async {
      final transport = Scripted({
        'GET /api/notifications': configReply([
          hook(
            'w1',
            'https://hooks.example/one',
            secretRef: 'vault:notify/gone',
          ),
        ]),
        'GET /api/secrets': Response(
          status: 200,
          body: jsonEncode({'refs': []}),
        ),
      });
      final model = NotificationsModel(BridgeClient(transport));
      addTearDown(model.dispose);
      await model.load();

      expect(model.items.single.secret, NotifySecretState.missing);
      expect(model.items.single.secretLabel, 'No value at that reference');
    },
  );

  test(
    'a secrets backend that does not answer leaves the state unknown',
    () async {
      final transport = Scripted({
        'GET /api/notifications': configReply([
          hook(
            'w1',
            'https://hooks.example/one',
            secretRef: 'vault:notify/signing',
          ),
        ]),
        'GET /api/secrets': Response(
          status: 502,
          body: jsonEncode({'error': 'the secrets backend is away'}),
        ),
      });
      final model = NotificationsModel(BridgeClient(transport));
      addTearDown(model.dispose);
      await model.load();

      // The list still reads; only the secret's state is unknown.
      expect(model.error, isNull);
      expect(model.secretRefsKnown, isFalse);
      expect(model.items.single.secret, NotifySecretState.unknown);
    },
  );

  test('an added destination writes the whole list with the revision read', () async {
    final transport = Scripted({
      'GET /api/notifications': configReply([
        hook('w1', 'https://hooks.example/one'),
      ], revision: 4),
      'GET /api/secrets': Response(status: 200, body: jsonEncode({'refs': []})),
      'PUT /api/notifications': configReply([
        hook('w1', 'https://hooks.example/one'),
        hook('w2', 'https://hooks.example/two', events: ['budget']),
      ], revision: 5),
    });
    final model = NotificationsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    model.edit(NotificationsModel.blank());
    model.change(
      NotificationsModel.blank().copyWith(
        url: ' https://hooks.example/two ',
        events: ['budget'],
      ),
    );
    await model.save();

    expect(model.saveState, SaveState.clean);
    final body = bodyOf(transport, 'PUT', '/api/notifications') as Map;
    expect(body['revision'], 4, reason: 'the revision this screen read');
    final sent = (body['webhooks'] as List).cast<Map>();
    expect(sent, hasLength(2));
    expect(
      sent.last['url'],
      'https://hooks.example/two',
      reason: 'the address is trimmed',
    );
    expect(sent.last['events'], ['budget']);
    // The list now holds what the bridge answered, at the revision it moved to.
    expect(model.items, hasLength(2));
    expect(model.items.last.id, 'w2');
    expect(transport.requests.where((r) => r.method == 'PUT'), hasLength(1));
  });

  test('an edit keeps the destination where the list had it', () async {
    final transport = Scripted({
      'GET /api/notifications': configReply([
        hook('w1', 'https://hooks.example/one'),
        hook('w2', 'https://hooks.example/two', events: ['budget']),
      ]),
      'GET /api/secrets': Response(status: 200, body: jsonEncode({'refs': []})),
      'PUT /api/notifications': configReply([
        hook('w1', 'https://hooks.example/one'),
        hook('w2', 'https://hooks.example/two-changed', events: ['budget']),
      ]),
    });
    final model = NotificationsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    model.edit(model.items.last);
    model.change(
      model.items.last.copyWith(url: 'https://hooks.example/two-changed'),
    );
    await model.save();

    final sent =
        ((bodyOf(transport, 'PUT', '/api/notifications') as Map)['webhooks']
                as List)
            .cast<Map>();
    expect(sent, hasLength(2));
    expect(sent.first['id'], 'w1', reason: 'the one not edited is untouched');
    expect(sent.last['id'], 'w2');
    expect(sent.last['url'], 'https://hooks.example/two-changed');
    expect(model.items.last.url, 'https://hooks.example/two-changed');
  });

  test('an event filter toggles on and off in the bridge order', () {
    const row = NotifyRow(
      id: 'w1',
      url: 'https://hooks.example/one',
      events: ['needs_you'],
    );
    final withBudget = row.withEventToggled('budget');
    expect(withBudget.events, ['needs_you', 'budget']);
    expect(withBudget.withEventToggled('needs_you').events, ['budget']);
    // An event this build does not know is kept, never silently erased.
    const newer = NotifyRow(
      id: 'w1',
      url: 'https://hooks.example/one',
      events: ['needs_you', 'a_kind_from_a_newer_bridge'],
    );
    expect(
      newer.withEventToggled('budget').events,
      contains('a_kind_from_a_newer_bridge'),
    );
    expect(newer.eventsLabel, contains('a_kind_from_a_newer_bridge'));
  });

  test(
    'a save against a stale revision is a conflict the screen reloads',
    () async {
      final transport = Scripted({
        'GET /api/notifications': configReply([
          hook('w1', 'https://hooks.example/one'),
        ], revision: 2),
        'GET /api/secrets': Response(
          status: 200,
          body: jsonEncode({'refs': []}),
        ),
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

      model.edit(model.items.single);
      model.change(
        model.items.single.copyWith(url: 'https://hooks.example/edited'),
      );
      await model.save();

      expect(model.saveState, SaveState.stale);
      expect(model.saveError, contains('changed since it was read'));
      // Nothing was overwritten: the edit is still open for a reload.
      expect(model.editing, isNotNull);
      expect(model.items.single.url, 'https://hooks.example/one');

      // The reload reads the list again and keeps the edit to apply on top.
      transport.replies['GET /api/notifications'] = configReply([
        hook('w1', 'https://hooks.example/one-by-someone-else'),
      ], revision: 3);
      await model.reloadAfterStale();
      expect(model.saveState, SaveState.dirty);
      expect(
        model.items.single.url,
        'https://hooks.example/one-by-someone-else',
      );
      expect(model.editing?.url, 'https://hooks.example/edited');
    },
  );

  test('removing a destination writes the list without it', () async {
    final transport = Scripted({
      'GET /api/notifications': configReply([
        hook('w1', 'https://hooks.example/one'),
        hook('w2', 'https://hooks.example/two'),
      ]),
      'GET /api/secrets': Response(status: 200, body: jsonEncode({'refs': []})),
      'PUT /api/notifications': configReply([
        hook('w2', 'https://hooks.example/two'),
      ]),
    });
    final model = NotificationsModel(BridgeClient(transport));
    addTearDown(model.dispose);
    await model.load();

    await model.remove(model.items.first);

    final sent =
        ((bodyOf(transport, 'PUT', '/api/notifications') as Map)['webhooks']
                as List)
            .cast<Map>();
    expect(sent, hasLength(1));
    expect(sent.single['id'], 'w2');
    expect(model.items, hasLength(1));
    expect(model.items.single.id, 'w2');
  });

  test(
    'a new webhook sends no id and adopts the id the bridge assigns',
    () async {
      // The bridge owns destination ids: blank() sends an empty id and
      // notificationsPut fills it with newAgentID (web/bridge/notify.go), the
      // same authority that names agents and push devices. A client-side
      // host+counter would collide across clients, so the plan's step 2 id rule
      // is recorded as void in the plan's Rulings.
      expect(NotificationsModel.blank().id, isEmpty);
      final transport = Scripted({
        'GET /api/notifications': configReply([]),
        'GET /api/secrets': Response(
          status: 200,
          body: jsonEncode({'refs': []}),
        ),
        'PUT /api/notifications': configReply([
          hook('bridge-chosen-id', 'https://hooks.example/new'),
        ]),
      });
      final model = NotificationsModel(BridgeClient(transport));
      addTearDown(model.dispose);
      await model.load();

      model.edit(NotificationsModel.blank());
      model.change(
        NotificationsModel.blank().copyWith(url: 'https://hooks.example/new'),
      );
      await model.save();

      final sent =
          ((bodyOf(transport, 'PUT', '/api/notifications') as Map)['webhooks']
                  as List)
              .cast<Map>();
      expect(sent.single['id'], isEmpty, reason: 'the bridge assigns the id');
      expect(model.items.single.id, 'bridge-chosen-id');
    },
  );

  test('a new webhook posts every event by default', () {
    final blank = NotificationsModel.blank();
    // A new destination hears about everything until someone unticks it. The
    // names are the bridge's own (`web/bridge/notify.go`, `notifyEvents`); a
    // destination naming none would be stored and never posted to, which is
    // why the save below refuses that.
    expect(blank.events, [
      'needs_you',
      'run_finished',
      'budget',
      'automation',
      'watch_fired',
      'network_block',
    ]);
  });

  test('a destination with no events cannot be saved', () async {
    final model = NotificationsModel.fixture();
    addTearDown(model.dispose);
    model.edit(NotificationsModel.blank());
    model.change(NotificationsModel.blank().copyWith(events: const []));

    await model.save();

    expect(model.saveState, SaveState.failed);
    expect(
      model.saveError,
      'Choose at least one event, or remove the webhook.',
    );
    // Nothing was written, so no destination that hears nothing exists.
    expect(model.items, isEmpty);
  });

  test('a webhook with no events says it receives nothing', () {
    const row = NotifyRow(
      id: 'w1',
      url: 'https://hooks.example/one',
      events: [],
    );
    expect(row.eventsLabel, 'No events: nothing is sent');
  });

  group('a test delivery', () {
    test('records each target, and a failure never reads accepted', () async {
      final transport = Scripted({
        'GET /api/notifications': configReply([
          hook('w1', 'https://hooks.example/one'),
          hook('w2', 'https://hooks.example/two'),
        ]),
        'GET /api/secrets': Response(
          status: 200,
          body: jsonEncode({'refs': []}),
        ),
        'POST /api/notifications/test': Response(
          status: 202,
          body: jsonEncode({
            'sent': 2,
            'id': 'test-1',
            'at': 1763352800000,
            'targets': [
              {'webhookId': 'w1', 'state': 'queued'},
              {'webhookId': 'w2', 'state': 'queued'},
            ],
          }),
        ),
        'GET /api/notifications/tests/test-1': Response(
          status: 200,
          body: jsonEncode({
            'sent': 2,
            'id': 'test-1',
            'targets': [
              {'webhookId': 'w1', 'state': 'accepted'},
              {
                'webhookId': 'w2',
                'state': 'failed',
                'detail': 'the receiver answered 502',
              },
            ],
          }),
        ),
      });
      final model = NotificationsModel(BridgeClient(transport));
      addTearDown(model.dispose);
      await model.load();

      await model.sendTest();

      expect(model.test?.id, 'test-1');
      expect(model.items.first.test?.state, NotifyTestState.notifyTestAccepted);
      expect(model.items.last.test?.state, NotifyTestState.notifyTestFailed);
      expect(model.items.last.test?.detail, 'the receiver answered 502');
      // A failed target is never worded as accepted, let alone delivered.
      expect(notifyTestStateWord(NotifyTestState.notifyTestFailed), 'Failed');
      expect(
        notifyTestStateWord(NotifyTestState.notifyTestAccepted),
        'Accepted by the receiver',
      );
      for (final word in NotifyTestState.values) {
        expect(
          notifyTestStateWord(word).toLowerCase(),
          isNot(contains('delivered')),
          reason: 'nothing the bridge knows may be called delivered',
        );
      }
      expect(transport.requests.where((r) => r.method == 'POST'), hasLength(1));
      expect(
        transport.requests.where(
          (r) => r.path == '/api/notifications/tests/test-1',
        ),
        hasLength(1),
        reason: 'the run is read back once, so a target that answered shows so',
      );
    });

    test('a target the bridge still holds as queued stays queued', () async {
      final transport = Scripted({
        'GET /api/notifications': configReply([
          hook('w1', 'https://hooks.example/one'),
        ]),
        'GET /api/secrets': Response(
          status: 200,
          body: jsonEncode({'refs': []}),
        ),
        'POST /api/notifications/test': Response(
          status: 202,
          body: jsonEncode({
            'sent': 1,
            'id': 'test-1',
            'targets': [
              {'webhookId': 'w1', 'state': 'queued'},
            ],
          }),
        ),
        'GET /api/notifications/tests/test-1': Response(
          status: 200,
          body: jsonEncode({
            'sent': 1,
            'id': 'test-1',
            'targets': [
              {'webhookId': 'w1', 'state': 'queued'},
            ],
          }),
        ),
      });
      final model = NotificationsModel(BridgeClient(transport));
      addTearDown(model.dispose);
      await model.load();

      await model.sendTest();
      expect(model.items.single.test?.state, NotifyTestState.notifyTestQueued);
      expect(notifyTestStateWord(NotifyTestState.notifyTestQueued), 'Queued');
    });

    test('sends to one destination when one is named', () async {
      final transport = Scripted({
        'GET /api/notifications': configReply([
          hook('w1', 'https://hooks.example/one'),
          hook('w2', 'https://hooks.example/two'),
        ]),
        'GET /api/secrets': Response(
          status: 200,
          body: jsonEncode({'refs': []}),
        ),
        'POST /api/notifications/test': Response(
          status: 202,
          body: jsonEncode({
            'sent': 1,
            'id': 'test-2',
            'targets': [
              {'webhookId': 'w2', 'state': 'accepted'},
            ],
          }),
        ),
        'GET /api/notifications/tests/test-2': Response(
          status: 200,
          body: jsonEncode({
            'sent': 1,
            'id': 'test-2',
            'targets': [
              {'webhookId': 'w2', 'state': 'accepted'},
            ],
          }),
        ),
      });
      final model = NotificationsModel(BridgeClient(transport));
      addTearDown(model.dispose);
      await model.load();

      await model.sendTest(webhookId: 'w2');

      final sent = bodyOf(transport, 'POST', '/api/notifications/test') as Map;
      expect(sent['webhookId'], 'w2');
      expect(model.items.first.test, isNull, reason: 'w1 was not a target');
      expect(model.items.last.test?.state, NotifyTestState.notifyTestAccepted);
    });

    test('a transport failure is reported, not read as a delivery', () async {
      final transport = Scripted({
        'GET /api/notifications': configReply([
          hook('w1', 'https://hooks.example/one'),
        ]),
        'GET /api/secrets': Response(
          status: 200,
          body: jsonEncode({'refs': []}),
        ),
        'POST /api/notifications/test': Response(
          status: 502,
          body: jsonEncode({'error': 'the request could not be sent'}),
        ),
      });
      final model = NotificationsModel(BridgeClient(transport));
      addTearDown(model.dispose);
      await model.load();

      Object? failure;
      try {
        await model.sendTest();
      } catch (error) {
        failure = error;
      }
      expect(failure, isA<BridgeFailure>());
      expect(describeFailure(failure!), contains('could not be sent'));
      // Nothing was recorded, so nothing reads as queued or accepted.
      expect(model.test, isNull);
      expect(model.items.single.test, isNull);
    });

    test('a run that has aged out says so rather than inventing an answer', () async {
      final transport = Scripted({
        'GET /api/notifications': configReply([
          hook('w1', 'https://hooks.example/one'),
        ]),
        'GET /api/secrets': Response(
          status: 200,
          body: jsonEncode({'refs': []}),
        ),
        'POST /api/notifications/test': Response(
          status: 202,
          body: jsonEncode({
            'sent': 1,
            'id': 'test-1',
            'targets': [
              {'webhookId': 'w1', 'state': 'queued'},
            ],
          }),
        ),
        'GET /api/notifications/tests/test-1': Response(
          status: 404,
          body: jsonEncode({'error': 'no such test'}),
        ),
      });
      final model = NotificationsModel(BridgeClient(transport));
      addTearDown(model.dispose);
      await model.load();

      Object? failure;
      try {
        await model.sendTest();
      } catch (error) {
        failure = error;
      }
      expect(failure, isA<BridgeFailure>());
      // The queued answer the bridge gave is kept: it is the last thing known.
      expect(model.test?.id, 'test-1');
      expect(model.items.single.test?.state, NotifyTestState.notifyTestQueued);
    });
  });

  test('a fixture model sends a test without a bridge', () async {
    final model = NotificationsModel.fixture(
      webhooks: const [
        NotifyWebhook(id: 'w1', url: 'https://hooks.example/one', events: []),
      ],
    );
    addTearDown(model.dispose);
    expect(model.items.single.url, 'https://hooks.example/one');
    final run = await model.sendTest();
    expect(run.sent, 1);
    expect(model.items.single.test?.state, NotifyTestState.notifyTestQueued);
  });

  group('this device', () {
    Response pushConfigReply({
      bool available = true,
      String? key = 'application-key',
      String? reason,
      List<Map<String, Object?>> devices = const [],
    }) => Response(
      status: 200,
      body: jsonEncode({
        'available': available,
        'reason': ?reason,
        'applicationServerKey': ?key,
        'devices': devices,
        'revision': 1,
      }),
    );

    Map<String, Object?> pushDevice(
      String id,
      String name, {
      bool needsRenewal = false,
    }) => {
      'id': id,
      'name': name,
      'events': ['needs_you'],
      'needsRenewal': ?(needsRenewal ? true : null),
    };

    test('enabling this device registers it and remembers the id', () async {
      final push = FakePush();
      final transport = Scripted({
        'GET /api/notifications': configReply([]),
        'GET /api/push': pushConfigReply(devices: [pushDevice('d1', 'phone')]),
        'POST /api/push/subscriptions': Response(
          status: 200,
          body: jsonEncode(pushDevice('d1', 'phone')),
        ),
      });
      final model = NotificationsModel(
        BridgeClient(transport),
        push: push,
        host: 'strix',
      );
      addTearDown(model.dispose);
      await model.load();
      expect(model.deviceState, DeviceNotificationsState.ready);

      await model.enableThisDevice('phone');

      expect(model.pushFailure, isNull);
      final written = bodyOf(
        transport,
        'POST',
        '/api/push/subscriptions',
      ) as Map<String, dynamic>;
      expect(written['name'], 'phone');
      final subscription = written['subscription'] as Map<String, dynamic>;
      expect(
        subscription['endpoint'],
        'https://push.example.net/send/this-device',
      );
      // The keys travel to the daemon in the body and nowhere else.
      expect(subscription['keys']['auth'], 'auth-secret');
      expect(push.lastKey, 'application-key');
      expect(push.deviceId('strix'), 'd1');
      expect(model.deviceState, DeviceNotificationsState.enabled);
    });

    test('a refused permission registers nothing', () async {
      final push = FakePush(answer: PushPermission.denied);
      final transport = Scripted({
        'GET /api/notifications': configReply([]),
        'GET /api/push': pushConfigReply(devices: [pushDevice('d1', 'phone')]),
      });
      final model = NotificationsModel(BridgeClient(transport), push: push);
      addTearDown(model.dispose);
      await model.load();

      await model.enableThisDevice('phone');

      expect(push.permissionRequests, 1);
      expect(
        transport.requests.where((request) => request.method == 'POST'),
        isEmpty,
        reason: 'nothing is registered when the person said no',
      );
      expect(model.pushFailure, contains('refused'));
      expect(model.deviceState, DeviceNotificationsState.permissionDenied);
    });

    test('an iOS tab is told to install, and is offered no action', () async {
      final push = FakePush(support: PushSupport.needsInstall);
      final transport = Scripted({
        'GET /api/notifications': configReply([]),
        'GET /api/push': pushConfigReply(),
      });
      final model = NotificationsModel(BridgeClient(transport), push: push);
      addTearDown(model.dispose);
      await model.load();
      expect(model.deviceState, DeviceNotificationsState.needsInstall);

      await model.enableThisDevice('phone');
      expect(push.permissionRequests, 0);
    });

    test('a daemon that cannot deliver says why', () async {
      final push = FakePush();
      final transport = Scripted({
        'GET /api/notifications': configReply([]),
        'GET /api/push': pushConfigReply(
          available: false,
          key: null,
          reason: 'this daemon has no Web Push sender.',
        ),
      });
      final model = NotificationsModel(BridgeClient(transport), push: push);
      addTearDown(model.dispose);
      await model.load();
      expect(model.deviceState, DeviceNotificationsState.daemonUnavailable);
      expect(model.pushUnavailableReason, contains('no Web Push sender'));
    });

    test('a phone with no distributor says so, and cannot enable', () async {
      final push = FakePush(
        support: PushSupport.needsDistributor,
        platform: PushPlatform.phone,
      );
      final transport = Scripted({
        'GET /api/notifications': configReply([]),
        'GET /api/push': pushConfigReply(devices: [pushDevice('d1', 'phone')]),
      });
      final model = NotificationsModel(BridgeClient(transport), push: push);
      addTearDown(model.dispose);
      await model.load();
      expect(model.deviceState, DeviceNotificationsState.needsDistributor);

      await model.enableThisDevice('phone');

      expect(push.permissionRequests, 0);
      expect(
        transport.requests.where((request) => request.method == 'POST'),
        isEmpty,
      );
      expect(model.pushFailure, contains('distributor'));
    });

    test('a phone subscribes without the application server key', () async {
      final push = FakePush(platform: PushPlatform.phone);
      final transport = Scripted({
        'GET /api/notifications': configReply([]),
        'GET /api/push': pushConfigReply(
          key: null,
          devices: [pushDevice('d1', 'phone')],
        ),
        'POST /api/push/subscriptions': Response(
          status: 200,
          body: jsonEncode(pushDevice('d1', 'phone')),
        ),
      });
      final model = NotificationsModel(
        BridgeClient(transport),
        push: push,
        host: 'strix',
      );
      addTearDown(model.dispose);
      await model.load();
      expect(model.deviceState, DeviceNotificationsState.ready);

      await model.enableThisDevice('phone');

      expect(model.pushFailure, isNull);
      expect(push.lastKey, '');
      expect(model.deviceState, DeviceNotificationsState.enabled);
    });

    test('disabling this device drops the browser subscription too', () async {
      final push = FakePush()..rememberDeviceId('strix', 'd1');
      final transport = Scripted({
        'GET /api/notifications': configReply([]),
        'GET /api/push': pushConfigReply(devices: [pushDevice('d1', 'phone')]),
        'DELETE /api/push/subscriptions/d1': const Response(status: 204),
      });
      final model = NotificationsModel(
        BridgeClient(transport),
        push: push,
        host: 'strix',
      );
      addTearDown(model.dispose);
      await model.load();
      expect(model.deviceState, DeviceNotificationsState.enabled);

      await model.disableDevice('d1');

      expect(model.pushFailure, isNull);
      expect(push.unsubscribed, isTrue);
      expect(push.deviceId('strix'), isNull);
    });

    test('disabling one host keeps another host\'s subscription', () async {
      final push = FakePush()
        ..rememberDeviceId('strix', 'd1')
        ..rememberDeviceId('box', 'd2');
      final transport = Scripted({
        'GET /api/notifications': configReply([]),
        'GET /api/push': pushConfigReply(devices: [pushDevice('d1', 'phone')]),
        'DELETE /api/push/subscriptions/d1': const Response(status: 204),
      });
      final model = NotificationsModel(
        BridgeClient(transport),
        push: push,
        host: 'strix',
        peers: () => ['strix', 'box'],
      );
      addTearDown(model.dispose);
      await model.load();

      await model.disableDevice('d1');

      expect(push.deviceId('strix'), isNull);
      expect(push.unsubscribed, isFalse);
      expect(push.deviceId('box'), 'd2');
    });

    test('rotating the key marks the devices for renewal', () async {
      final push = FakePush()..rememberDeviceId('strix', 'd1');
      final transport = Scripted({
        'GET /api/notifications': configReply([]),
        'GET /api/push': pushConfigReply(devices: [pushDevice('d1', 'phone')]),
        'POST /api/push/key/rotate': pushConfigReply(
          devices: [pushDevice('d1', 'phone', needsRenewal: true)],
        ),
      });
      final model = NotificationsModel(
        BridgeClient(transport),
        push: push,
        host: 'strix',
      );
      addTearDown(model.dispose);
      await model.load();

      await model.rotateApplicationKey();

      expect(model.pushDevices.single.needsRenewal, isTrue);
      expect(model.thisDeviceNeedsRenewal, isTrue);
    });

    test('a fixture with no adapter cannot enable anything', () {
      final model = NotificationsModel.fixture();
      addTearDown(model.dispose);
      expect(model.deviceState, DeviceNotificationsState.unavailable);
    });
  });
}
