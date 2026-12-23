import 'dart:convert';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/bridge_client.dart';
import 'package:marshal_app/src/client/contract.g.dart' show PushRegistration;
import 'package:marshal_app/src/client/push.dart';
import 'package:marshal_app/src/client/transport.dart';
import 'package:marshal_app/src/model/device_push.dart';
import 'package:marshal_app/src/model/place.dart';

import '../support/fake_push.dart';

/// A transport that answers canned routes and records what was asked, so a
/// test can read the exact request the push made.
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

Response pushConfigReply({List<Map<String, Object?>> devices = const []}) =>
    Response(
      status: 200,
      body: jsonEncode({
        'available': true,
        'applicationServerKey': 'application-key',
        'devices': devices,
        'revision': 3,
      }),
    );

Map<String, Object?> device(
  String id,
  String name, {
  bool needsRenewal = false,
}) => {
  'id': id,
  'name': name,
  'events': ['needs_you'],
  'needsRenewal': ?(needsRenewal ? true : null),
};

/// The plaintext the daemon's sender encrypts: the same object
/// `web/bridge/webpush.go` calls its `pushPayload`.
List<int> payload({
  String title = 'An agent needs you',
  String body = 'strix is waiting for an answer.',
  String url = 'https://box.tailnet.ts.net/#chat/a-1',
  String tag = 'needs_you',
  Object? actions,
}) => utf8.encode(
  jsonEncode({
    'title': title,
    'body': body,
    'url': url,
    'tag': tag,
    'actions': ?actions,
  }),
);

DevicePushHost hostAt(String name, String url, [Scripted? transport]) =>
    DevicePushHost(
      name: name,
      url: Uri.parse(url),
      client: BridgeClient(transport ?? Scripted({})),
    );

void main() {
  group('payload', () {
    test('a decrypted daemon payload is read', () {
      final delivery = parsePushDelivery(payload(), decrypted: true);

      expect(delivery, isNotNull);
      expect(delivery!.title, 'An agent needs you');
      expect(delivery.body, 'strix is waiting for an answer.');
      expect(delivery.url, 'https://box.tailnet.ts.net/#chat/a-1');
      expect(delivery.tag, 'needs_you');
    });

    test('an undecrypted message is never shown', () {
      expect(parsePushDelivery(payload(), decrypted: false), isNull);
    });

    test('a payload with actions reads them, at most two', () {
      final withTwo = parsePushDelivery(
        payload(actions: ['main', 'release']),
        decrypted: true,
      );
      expect(withTwo!.actions, ['main', 'release']);
      final withNone = parsePushDelivery(
        payload(actions: ['a', 'b', 'c']),
        decrypted: true,
      );
      expect(withNone!.actions, isEmpty);
    });

    test('a payload with bad actions is still shown', () {
      final delivery = parsePushDelivery(
        payload(actions: ['main', 7]),
        decrypted: true,
      );
      expect(delivery, isNotNull);
      expect(delivery!.title, 'An agent needs you');
      expect(delivery.actions, isEmpty);
    });

    test('malformed or incomplete JSON is dropped', () {
      expect(
        parsePushDelivery(utf8.encode('not json'), decrypted: true),
        isNull,
      );
      expect(
        parsePushDelivery(utf8.encode('{"title":"x"}'), decrypted: true),
        isNull,
      );
      expect(
        parsePushDelivery(
          utf8.encode('{"title":1,"body":"b","url":"u","tag":"t"}'),
          decrypted: true,
        ),
        isNull,
      );
    });
  });

  group('link', () {
    final hosts = [
      hostAt('box', 'https://box.tailnet.ts.net'),
      // A daemon published under a subpath keeps its links under it.
      hostAt('home', 'https://home.example/marshal'),
    ];

    test('a thread link opens on the host whose origin it names', () {
      const delivery = PushDelivery(
        title: 't',
        body: 'b',
        url: 'https://box.tailnet.ts.net/#chat/a-1',
        tag: 'needs_you',
      );

      final link = linkOf(delivery, hosts)!;

      expect(link.host, 'box');
      expect(link.place, const Place(PlaceKind.thread, host: 'box', id: 'a-1'));
    });

    test('a launch link below the daemon subpath opens its thread', () {
      const delivery = PushDelivery(
        title: 't',
        body: 'b',
        url: 'https://home.example/marshal/#chat/a-2',
        tag: 'needs_you',
      );

      final link = linkOf(delivery, hosts)!;

      expect(link.host, 'home');
      expect(
        link.place,
        const Place(PlaceKind.thread, host: 'home', id: 'a-2'),
      );
    });

    test(
      'a Floor link on the daemon\'s own host names the host it came from',
      () {
        const delivery = PushDelivery(
          title: 'Ship the fix',
          body: 'box: Ship the fix',
          url: 'https://box.tailnet.ts.net/floor?item=42&ask=o-1',
          tag: 'box:approval:o-1',
        );

        final link = linkOf(delivery, hosts)!;

        expect(link.host, 'box');
        expect(link.place, Place.floorWithItem('box', '42'));
      },
    );

    test('a Floor link that names its host keeps it', () {
      const delivery = PushDelivery(
        title: 'Ship the fix',
        body: 'box: Ship the fix',
        url: 'https://box.tailnet.ts.net/floor?item=box/42&ask=o-1',
        tag: 'box:approval:o-1',
      );

      final link = linkOf(delivery, hosts)!;

      expect(link.host, 'box');
      expect(link.place.floorItem, (host: 'box', id: '42'));
    });

    test('a message for a host the app no longer knows is dropped', () {
      const delivery = PushDelivery(
        title: 't',
        body: 'b',
        url: 'https://gone.example/#chat/a-1',
        tag: 'needs_you',
      );

      expect(linkOf(delivery, hosts), isNull);
    });

    test('a link this build cannot open is dropped', () {
      const delivery = PushDelivery(
        title: 't',
        body: 'b',
        url: 'https://box.tailnet.ts.net/#roadmap/something-else',
        tag: 'needs_you',
      );

      expect(linkOf(delivery, hosts), isNull);
    });
  });

  group('messages', () {
    test('each event kind is shown in the channel of that kind', () {
      final push = FakePush();
      final opened = <Place>[];
      final devicePush = DevicePush(
        push: push,
        hosts: () => [hostAt('box', 'https://box.tailnet.ts.net')],
        open: opened.add,
      );

      devicePush.receive(
        payload(
          url: 'https://box.tailnet.ts.net/#chat/a-1',
          tag: 'run_finished',
        ),
        true,
      );
      devicePush.receive(
        payload(
          title: 'Ship the fix',
          body: 'box is waiting for an answer.',
          url: 'https://box.tailnet.ts.net/#chat/a-1',
          tag: 'box:approval:r1',
        ),
        true,
      );

      expect(push.shown, hasLength(2));
      expect(push.shown.first.channel, 'run_finished');
      expect(push.shown.last.channel, 'needs_you');
      expect(push.shown.last.delivery.body, 'box is waiting for an answer.');
      expect(opened, isEmpty);
    });

    test('a message for a host the app no longer knows shows nothing', () {
      final push = FakePush();
      final devicePush = DevicePush(
        push: push,
        hosts: () => [hostAt('box', 'https://box.tailnet.ts.net')],
        open: (_) {},
      );

      devicePush.receive(payload(url: 'https://gone.example/#chat/a-1'), true);

      expect(push.shown, isEmpty);
    });

    test('a message that was not decrypted shows nothing', () {
      final push = FakePush();
      final devicePush = DevicePush(
        push: push,
        hosts: () => [hostAt('box', 'https://box.tailnet.ts.net')],
        open: (_) {},
      );

      devicePush.receive(payload(), false);

      expect(push.shown, isEmpty);
    });
  });

  group('endpoint', () {
    test('a new endpoint replaces every host that held one', () async {
      final push = FakePush()
        ..rememberDeviceId('box', 'd1')
        ..rememberDeviceId('home', 'd2');
      final boxTransport = Scripted({
        'GET /api/push': pushConfigReply(
          devices: [device('d1', 'phone', needsRenewal: true)],
        ),
        'POST /api/push/subscriptions': Response(
          status: 200,
          body: jsonEncode(device('d1', 'phone')),
        ),
      });
      final homeTransport = Scripted({
        'GET /api/push': pushConfigReply(devices: [device('d2', 'laptop')]),
        'POST /api/push/subscriptions': Response(
          status: 200,
          body: jsonEncode(device('d2', 'laptop')),
        ),
      });
      final devicePush = DevicePush(
        push: push,
        hosts: () => [
          hostAt('box', 'https://box.tailnet.ts.net', boxTransport),
          hostAt('home', 'https://home.example/marshal', homeTransport),
        ],
        open: (_) {},
      );

      await devicePush.replaceEndpoint(
        const PushSubscriptionData(
          endpoint: 'https://push.example.net/new',
          p256dh: 'new-key',
          auth: 'new-auth',
        ),
      );

      final boxPost = boxTransport.requests.singleWhere(
        (request) => request.method == 'POST',
      );
      final written = boxPost.body! as PushRegistration;
      expect(written.id, 'd1');
      expect(written.name, 'phone');
      expect(written.events, ['needs_you']);
      expect(written.subscription.endpoint, 'https://push.example.net/new');
      expect(written.subscription.keys.p256DH, 'new-key');
      expect(written.subscription.keys.auth, 'new-auth');
      final homePost = homeTransport.requests.singleWhere(
        (request) => request.method == 'POST',
      );
      expect((homePost.body! as PushRegistration).id, 'd2');
      expect((homePost.body! as PushRegistration).name, 'laptop');
      expect(push.deviceId('box'), 'd1');
      expect(push.deviceId('home'), 'd2');
    });

    test('a host that no longer holds the device forgets it', () async {
      final push = FakePush()..rememberDeviceId('box', 'd1');
      final boxTransport = Scripted({
        'GET /api/push': pushConfigReply(devices: [device('d9', 'other')]),
      });
      final devicePush = DevicePush(
        push: push,
        hosts: () => [
          hostAt('box', 'https://box.tailnet.ts.net', boxTransport),
        ],
        open: (_) {},
      );

      await devicePush.replaceEndpoint(
        const PushSubscriptionData(
          endpoint: 'https://push.example.net/new',
          p256dh: 'new-key',
          auth: 'new-auth',
        ),
      );

      expect(
        boxTransport.requests.where((request) => request.method == 'POST'),
        isEmpty,
      );
      expect(push.deviceId('box'), isNull);
    });

    test('a host that did not answer does not stop the others', () async {
      final push = FakePush()
        ..rememberDeviceId('down', 'd1')
        ..rememberDeviceId('box', 'd2');
      final downTransport = Scripted({});
      final boxTransport = Scripted({
        'GET /api/push': pushConfigReply(devices: [device('d2', 'phone')]),
        'POST /api/push/subscriptions': Response(
          status: 200,
          body: jsonEncode(device('d2', 'phone')),
        ),
      });
      final devicePush = DevicePush(
        push: push,
        hosts: () => [
          hostAt('down', 'https://down.example', downTransport),
          hostAt('box', 'https://box.tailnet.ts.net', boxTransport),
        ],
        open: (_) {},
      );

      await devicePush.replaceEndpoint(
        const PushSubscriptionData(
          endpoint: 'https://push.example.net/new',
          p256dh: 'new-key',
          auth: 'new-auth',
        ),
      );

      expect(push.deviceId('down'), 'd1');
      expect(
        boxTransport.requests.where((request) => request.method == 'POST'),
        hasLength(1),
      );
    });
  });

  group('tap', () {
    test('a tap opens the place on the host its link names', () {
      final opened = <Place>[];
      final devicePush = DevicePush(
        push: FakePush(),
        hosts: () => [hostAt('box', 'https://box.tailnet.ts.net')],
        open: opened.add,
      );

      devicePush.openTap((
        payload: 'https://box.tailnet.ts.net/thread/box/t-9?ask=o-1',
        action: null,
      ));

      expect(opened, [const Place(PlaceKind.thread, host: 'box', id: 't-9')]);
    });

    test("a question's push opens the deck at it", () {
      final opened = <Place>[];
      final devicePush = DevicePush(
        push: FakePush(),
        hosts: () => [hostAt('box', 'https://box.tailnet.ts.net')],
        open: opened.add,
      );

      devicePush.openTap((
        payload:
            'https://box.tailnet.ts.net/thread/box/t-9?ask=inst:question:q-1',
        action: null,
      ));

      expect(opened, [Place.now(host: 'box', id: 'q-1', show: 'triage')]);
    });

    test('a factory push opens the deck at the item', () {
      final opened = <Place>[];
      final devicePush = DevicePush(
        push: FakePush(),
        hosts: () => [hostAt('box', 'https://box.tailnet.ts.net')],
        open: opened.add,
      );

      devicePush.openTap((
        payload: 'https://box.tailnet.ts.net/work/box/wo-1',
        action: null,
      ));

      expect(opened, [Place.now(host: 'box', id: 'wo-1', show: 'triage')]);
    });

    test("a pull request's push keeps its place", () {
      final opened = <Place>[];
      final devicePush = DevicePush(
        push: FakePush(),
        hosts: () => [hostAt('box', 'https://box.tailnet.ts.net')],
        open: opened.add,
      );

      devicePush.openTap((
        payload: 'https://box.tailnet.ts.net/pulls',
        action: null,
      ));

      expect(opened, [const Place(PlaceKind.pulls, host: 'box')]);
    });

    test('a button answers through the inbox', () {
      final opened = <Place>[];
      final answers = <(String, String, String)>[];
      final devicePush = DevicePush(
        push: FakePush(),
        hosts: () => [hostAt('box', 'https://box.tailnet.ts.net')],
        open: opened.add,
        answer: (host, id, label) => answers.add((host, id, label)),
      );

      devicePush.openTap((
        payload:
            'https://box.tailnet.ts.net/thread/box/t-9?ask=inst:question:q-1',
        action: 'main',
      ));

      expect(opened, [Place.now(host: 'box', id: 'q-1', show: 'triage')]);
      expect(answers, [('box', 'q-1', 'main')]);
    });

    test('a plain tap answers nothing', () {
      final answers = <(String, String, String)>[];
      final devicePush = DevicePush(
        push: FakePush(),
        hosts: () => [hostAt('box', 'https://box.tailnet.ts.net')],
        open: (_) {},
        answer: (host, id, label) => answers.add((host, id, label)),
      );

      devicePush.openTap((
        payload:
            'https://box.tailnet.ts.net/thread/box/t-9?ask=inst:question:q-1',
        action: null,
      ));

      expect(answers, isEmpty);
    });

    test('a link with an answer in its query answers nothing', () {
      final answers = <(String, String, String)>[];
      final devicePush = DevicePush(
        push: FakePush(),
        hosts: () => [hostAt('box', 'https://box.tailnet.ts.net')],
        open: (_) {},
        answer: (host, id, label) => answers.add((host, id, label)),
      );

      devicePush.openTap((
        payload:
            'https://box.tailnet.ts.net/thread/box/t-9'
            '?ask=inst:question:q-1&answer=main',
        action: null,
      ));

      expect(answers, isEmpty);
    });

    test('a tap for a host the app no longer knows opens nothing', () {
      final opened = <Place>[];
      final devicePush = DevicePush(
        push: FakePush(),
        hosts: () => [hostAt('box', 'https://box.tailnet.ts.net')],
        open: opened.add,
      );

      devicePush.openTap((
        payload: 'https://gone.example/thread/box/t-9',
        action: null,
      ));

      expect(opened, isEmpty);
    });
  });

  group('install', () {
    test('installing listens, checks and opens the launching tap', () async {
      final push = FakePush()
        ..launch = (
          payload: 'https://box.tailnet.ts.net/#chat/a-1',
          action: null,
        );
      final opened = <Place>[];
      final devicePush = DevicePush(
        push: push,
        hosts: () => [hostAt('box', 'https://box.tailnet.ts.net')],
        open: opened.add,
      );

      await devicePush.install();

      expect(push.checks, 1);
      expect(push.onEndpoint, isNotNull);
      expect(push.onMessage, isNotNull);
      expect(push.onTap, isNotNull);
      expect(opened, [const Place(PlaceKind.thread, host: 'box', id: 'a-1')]);
      // A tap while the app runs opens its place too.
      opened.clear();
      push.onTap!((
        payload: 'https://box.tailnet.ts.net/thread/box/t-2',
        action: null,
      ));
      expect(opened, [const Place(PlaceKind.thread, host: 'box', id: 't-2')]);
    });

    test('the background engine does not open a launching tap', () async {
      final push = FakePush()
        ..launch = (
          payload: 'https://box.tailnet.ts.net/#chat/a-1',
          action: null,
        );
      final opened = <Place>[];
      final devicePush = DevicePush(
        push: push,
        hosts: () => [hostAt('box', 'https://box.tailnet.ts.net')],
        open: opened.add,
      );

      await devicePush.install(openOnTap: false);

      expect(push.checks, 1);
      expect(push.onMessage, isNotNull);
      expect(opened, isEmpty);
    });
  });
}
