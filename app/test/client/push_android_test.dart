import 'dart:typed_data';

import 'package:flutter_test/flutter_test.dart';
import 'package:marshal_app/src/client/push_android_io.dart';
import 'package:marshal_app/src/client/push.dart';

/// The UnifiedPush connector as a test drives it: the distributor is
/// installed or not, registration succeeds or fails, and the connector's
/// callbacks are reached through here.
class FakeConnector implements UnifiedPushConnector {
  FakeConnector({
    this.installed = const ['org.unifiedpush.android.connector.ntfy'],
    this.answerOnRegister = true,
  });

  /// The distributors on the phone, as qualified identifiers.
  List<String> installed;

  /// How many times the app was registered.
  int registers = 0;

  /// How many times the app was unregistered.
  int unregisters = 0;

  /// The application server key the last registration named, if any.
  String? lastVapid;

  /// Whether registration fails, as a distributor with no network does.
  bool failRegistration = false;

  /// Whether registration answers with the stored endpoint, as the connector
  /// does for a distributor the app already registered with.
  bool answerOnRegister;

  String? endpointUrl = 'https://distributor.example/endpoint';
  String? endpointKey = 'p256dh-key';
  String? endpointAuth = 'auth-secret';

  void Function(String url, String? pubKey, String? auth)? onEndpoint;
  void Function(String reason)? onRegistrationFailed;
  void Function()? onUnregistered;
  void Function(Uint8List content, bool decrypted)? onMessage;

  @override
  Future<bool> initialize({
    required void Function(String url, String? pubKey, String? auth) onEndpoint,
    required void Function(String reason) onRegistrationFailed,
    required void Function() onUnregistered,
    required void Function(Uint8List content, bool decrypted) onMessage,
  }) async {
    this.onEndpoint = onEndpoint;
    this.onRegistrationFailed = onRegistrationFailed;
    this.onUnregistered = onUnregistered;
    this.onMessage = onMessage;
    return false;
  }

  @override
  Future<List<String>> distributors() async => installed;

  @override
  Future<void> saveDistributor(String distributor) async {}

  @override
  Future<void> register({String? vapid}) async {
    registers++;
    lastVapid = vapid;
    if (failRegistration) {
      onRegistrationFailed?.call('network');
      throw StateError('the distributor refused');
    }
    if (answerOnRegister) {
      onEndpoint!(endpointUrl!, endpointKey, endpointAuth);
    }
  }

  @override
  Future<void> unregister() async {
    unregisters++;
    onUnregistered?.call();
  }
}

/// The phone's notification channels and notifications as a test drives
/// them: whether notifications are allowed, and each one shown.
class FakeNotifications implements PushNotifications {
  FakeNotifications({this.allowed = false});

  bool allowed;

  /// Whether the channels were created.
  int created = 0;

  /// Each notification shown, in its channel and with its tag.
  final shown =
      <
        ({
          int id,
          String channel,
          String title,
          String body,
          String payload,
          String tag,
          List<String> actions,
          String? groupKey,
          bool groupSummary,
          bool groupChildren,
        })
      >[];

  /// The callback a tap on a notification reaches.
  void Function(PushTap tap)? onTap;

  /// The tap a launch by a tap names.
  PushTap? launch;

  @override
  Future<void> initialize(void Function(PushTap tap) onTap) async {
    this.onTap = onTap;
  }

  @override
  Future<PushTap?> launchTap() async => launch;

  @override
  Future<bool> enabled() async => allowed;

  @override
  Future<bool> requestPermission() async => allowed;

  @override
  Future<void> createChannels() async {
    created++;
  }

  @override
  Future<void> show({
    required int id,
    required String channel,
    required String title,
    required String body,
    required String payload,
    required String tag,
    List<String> actions = const [],
    String? groupKey,
    bool groupSummary = false,
    bool groupChildren = false,
  }) async {
    shown.add((
      id: id,
      channel: channel,
      title: title,
      body: body,
      payload: payload,
      tag: tag,
      actions: actions,
      groupKey: groupKey,
      groupSummary: groupSummary,
      groupChildren: groupChildren,
    ));
  }
}

void main() {
  test('a phone with no distributor says so and cannot subscribe', () async {
    final connector = FakeConnector(installed: const []);
    final notifications = FakeNotifications(allowed: true);
    final adapter = AndroidPushAdapter(
      connector: connector,
      notifications: notifications,
    );

    await adapter.check();

    expect(adapter.support, PushSupport.needsDistributor);
    expect(adapter.platform, PushPlatform.phone);
    expect(connector.registers, 0);
    expect(adapter.deviceId('strix'), isNull);
    Object? failure;
    try {
      await adapter.subscribe('application-key');
    } catch (error) {
      failure = error;
    }
    expect(failure, isA<StateError>());
  });

  test('a distributor is registered with on every check', () async {
    final connector = FakeConnector();
    final notifications = FakeNotifications(allowed: true);
    final adapter = AndroidPushAdapter(
      connector: connector,
      notifications: notifications,
    );

    await adapter.check();

    expect(adapter.support, PushSupport.available);
    expect(adapter.permission, PushPermission.granted);
    expect(connector.registers, 1);
    expect(connector.lastVapid, isNull);
    // A second check does not register the app twice.
    await adapter.check();
    expect(connector.registers, 1);
  });

  test('subscribing registers with the key and answers the endpoint', () async {
    final connector = FakeConnector();
    final notifications = FakeNotifications(allowed: true);
    final adapter = AndroidPushAdapter(
      connector: connector,
      notifications: notifications,
    );
    await adapter.check();

    final subscription = await adapter.subscribe('application-key');

    expect(subscription.endpoint, 'https://distributor.example/endpoint');
    expect(subscription.p256dh, 'p256dh-key');
    expect(subscription.auth, 'auth-secret');
    expect(connector.lastVapid, 'application-key');
    expect(await adapter.current(), same(subscription));
  });

  test('a refused registration is reported as a failure', () async {
    final connector = FakeConnector();
    final notifications = FakeNotifications(allowed: true);
    final adapter = AndroidPushAdapter(
      connector: connector,
      notifications: notifications,
    );
    await adapter.check();
    connector.failRegistration = true;

    Object? failure;
    try {
      await adapter.subscribe('application-key');
    } catch (error) {
      failure = error;
    }

    expect(failure, isNotNull);
  });

  test(
    'a phone asks for notification permission and records the answer',
    () async {
      final connector = FakeConnector();
      final notifications = FakeNotifications(allowed: false);
      final adapter = AndroidPushAdapter(
        connector: connector,
        notifications: notifications,
      );
      await adapter.check();
      expect(adapter.permission, PushPermission.prompt);

      expect(await adapter.requestPermission(), PushPermission.denied);
      notifications.allowed = true;
      expect(await adapter.requestPermission(), PushPermission.granted);
    },
  );

  test('one device ID is remembered per host', () async {
    final adapter = AndroidPushAdapter(
      connector: FakeConnector(),
      notifications: FakeNotifications(allowed: true),
    );

    expect(adapter.deviceId('box'), isNull);
    adapter.rememberDeviceId('box', 'd1');
    adapter.rememberDeviceId('home', 'd2');

    expect(adapter.deviceId('box'), 'd1');
    expect(adapter.deviceId('home'), 'd2');
    expect(adapter.deviceId('gone'), isNull);
    adapter.rememberDeviceId('box', null);
    expect(adapter.deviceId('box'), isNull);
    expect(adapter.deviceId('home'), 'd2');
  });

  test('unsubscribing unregisters the distributor', () async {
    final connector = FakeConnector();
    final adapter = AndroidPushAdapter(
      connector: connector,
      notifications: FakeNotifications(allowed: true),
    );
    await adapter.check();
    await adapter.subscribe('application-key');

    await adapter.unsubscribe();

    expect(connector.unregisters, 1);
    expect(await adapter.current(), isNull);
  });

  test('listening reaches a new endpoint, a message and a tap', () async {
    final connector = FakeConnector(answerOnRegister: false);
    final notifications = FakeNotifications(allowed: true);
    final adapter = AndroidPushAdapter(
      connector: connector,
      notifications: notifications,
    );
    final endpoints = <PushSubscriptionData>[];
    final messages = <({List<int> content, bool decrypted})>[];
    final taps = <PushTap>[];
    await adapter.check();
    adapter.listen(
      onEndpoint: (subscription) async => endpoints.add(subscription),
      onMessage: (content, decrypted) =>
          messages.add((content: content, decrypted: decrypted)),
      onTap: taps.add,
    );
    await Future<void>.delayed(Duration.zero);

    expect(notifications.created, 1);
    connector.onEndpoint!(
      'https://distributor.example/new',
      'new-key',
      'new-auth',
    );
    connector.onMessage!(Uint8List.fromList([1, 2, 3]), true);
    notifications.onTap!((
      payload: 'https://box.the.net/#chat/a-1',
      action: null,
    ));
    await Future<void>.delayed(Duration.zero);

    expect(endpoints.single.endpoint, 'https://distributor.example/new');
    expect(messages.single.content, [1, 2, 3]);
    expect(messages.single.decrypted, isTrue);
    expect(taps.single, (
      payload: 'https://box.the.net/#chat/a-1',
      action: null,
    ));
  });

  test('showing a notification names its channel, tag and payload', () async {
    final connector = FakeConnector();
    final notifications = FakeNotifications(allowed: true);
    final adapter = AndroidPushAdapter(
      connector: connector,
      notifications: notifications,
    );
    await adapter.check();
    adapter.listen(
      onEndpoint: (_) async {},
      onMessage: (_, _) {},
      onTap: (_) {},
    );
    const delivery = PushDelivery(
      title: 'An agent needs you',
      body: 'strix is waiting for an answer.',
      url: 'https://box.the.net/#chat/a-1',
      tag: 'strix:approval:r1',
    );

    await adapter.show(delivery, channel: pushChannelOf(delivery.tag));

    final shown = notifications.shown.single;
    expect(shown.channel, 'needs_you');
    expect(shown.title, delivery.title);
    expect(shown.body, delivery.body);
    expect(shown.payload, delivery.url);
    expect(shown.tag, delivery.tag);
    expect(shown.id, pushNotificationId(delivery.tag));
  });

  test('actions become buttons that open the app', () async {
    final notifications = FakeNotifications(allowed: true);
    final adapter = AndroidPushAdapter(
      connector: FakeConnector(),
      notifications: notifications,
    );
    adapter.listen(
      onEndpoint: (_) async {},
      onMessage: (_, _) {},
      onTap: (_) {},
    );
    const delivery = PushDelivery(
      title: 'Which branch?',
      body: 'Answer required',
      url: 'https://box.the.net/thread/box/t-1?ask=i:question:q-1',
      tag: 'i:question:q-1',
      actions: ['main', 'release'],
    );

    await adapter.show(delivery, channel: 'needs_you');

    expect(notifications.shown.single.actions, ['main', 'release']);
  });

  test(
    'two notifications from one host share a group and its summary',
    () async {
      final notifications = FakeNotifications(allowed: true);
      final adapter = AndroidPushAdapter(
        connector: FakeConnector(),
        notifications: notifications,
      );
      adapter.listen(
        onEndpoint: (_) async {},
        onMessage: (_, _) {},
        onTap: (_) {},
      );
      const first = PushDelivery(
        title: 'First',
        body: 'b',
        url: 'https://box.the.net/thread/box/t-1?ask=i:question:q-1',
        tag: 'i:question:q-1',
      );
      const second = PushDelivery(
        title: 'Second',
        body: 'b',
        url: 'https://box.the.net/thread/box/t-2?ask=i:approval:q-2',
        tag: 'i:approval:q-2',
      );

      await adapter.show(first, channel: 'needs_you', group: 'box');
      await adapter.show(second, channel: 'needs_you', group: 'box');

      expect(notifications.shown, hasLength(4));
      final a = notifications.shown[0];
      final summaryA = notifications.shown[1];
      final b = notifications.shown[2];
      final summaryB = notifications.shown[3];
      expect(a.groupKey, 'host:box');
      expect(b.groupKey, 'host:box');
      expect(a.groupSummary, isFalse);
      expect(summaryA.groupKey, 'host:box');
      expect(summaryA.groupSummary, isTrue);
      expect(summaryA.groupChildren, isTrue);
      expect(summaryA.id, pushNotificationId('group:box'));
      expect(summaryA.title, 'box');
      expect(summaryA.payload, 'https://box.the.net/now');
      expect(summaryB.id, summaryA.id);
    },
  );

  test('the launch payload is read when the app started from a tap', () async {
    final notifications = FakeNotifications(allowed: true)
      ..launch = (payload: 'https://box.the.net/#chat/a-1', action: 'main');
    final adapter = AndroidPushAdapter(
      connector: FakeConnector(),
      notifications: notifications,
    );
    adapter.listen(
      onEndpoint: (_) async {},
      onMessage: (_, _) {},
      onTap: (_) {},
    );

    expect(await adapter.launchTap(), (
      payload: 'https://box.the.net/#chat/a-1',
      action: 'main',
    ));
  });

  test('an occurrence and an event kind each have their channel', () {
    expect(pushChannelOf('strix:approval:r1'), 'needs_you');
    expect(pushChannelOf('needs_you'), 'needs_you');
    expect(pushChannelOf('run_finished'), 'run_finished');
    expect(pushChannelOf('budget'), 'budget');
    expect(pushChannelOf('automation'), 'automation');
    expect(pushChannelOf('watch_fired'), 'watch_fired');
    expect(pushChannelOf('network_block'), 'network_block');
    // A tag this build does not know is shown rather than hidden.
    expect(pushChannelOf('nope'), 'needs_you');
    // The same tag always has the same ID, so a repeat replaces it.
    expect(pushNotificationId('r1'), pushNotificationId('r1'));
    expect(pushNotificationId('r1'), isNot(pushNotificationId('r2')));
  });
}
