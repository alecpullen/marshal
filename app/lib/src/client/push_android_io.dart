import 'dart:async';
import 'dart:typed_data';

import 'package:flutter/services.dart' show MissingPluginException;
import 'package:flutter_local_notifications/flutter_local_notifications.dart';
import 'package:unifiedpush/unifiedpush.dart' as up;

import 'preference_store.dart';
import 'push.dart';

// The phone's push client (docs/native-apps/design.md, D4; plan 4, tasks 2 and
// 3). A UnifiedPush distributor the person installs — ntfy is one — hands this
// app an endpoint for a Web Push subscription, and the connector the Flutter
// ecosystem provides makes the key pair on the phone and decrypts each message
// before this app sees it. The private key never reaches the app, the daemon or
// the network: the connector keeps it on the device.
//
// Nothing here logs an endpoint or a key: a subscription's endpoint is a
// credential, and the connector's keys are credentials too.
//
// Both platform pieces sit behind one interface each, so a test drives the
// adapter with a scripted connector and a scripted notifier, and no test needs
// an Android device, a distributor or a real notification.

/// The UnifiedPush connector's calls, behind one interface.
///
/// The connector reports a new endpoint, a failed registration, an
/// unregistration and each decrypted message through the callbacks
/// [initialize] takes; the rest are the calls a person's choice of
/// distributor is made with.
abstract interface class UnifiedPushConnector {
  /// Initializes the connector and registers the callbacks. It answers whether
  /// a distributor is already registered.
  Future<bool> initialize({
    required void Function(String url, String? pubKey, String? auth) onEndpoint,
    required void Function(String reason) onRegistrationFailed,
    required void Function() onUnregistered,
    required void Function(Uint8List content, bool decrypted) onMessage,
  });

  /// The distributors installed on this phone, as qualified identifiers.
  Future<List<String>> distributors();

  /// Saves the distributor the person chose.
  Future<void> saveDistributor(String distributor);

  /// Registers the app with the saved distributor for [vapid]'s application
  /// server key, when one is given.
  Future<void> register({String? vapid});

  /// Unregisters the app: the distributor stops sending it messages.
  Future<void> unregister();
}

class _PluginConnector implements UnifiedPushConnector {
  const _PluginConnector();

  @override
  Future<bool> initialize({
    required void Function(String url, String? pubKey, String? auth) onEndpoint,
    required void Function(String reason) onRegistrationFailed,
    required void Function() onUnregistered,
    required void Function(Uint8List content, bool decrypted) onMessage,
  }) => up.UnifiedPush.initialize(
    onNewEndpoint: (endpoint, _) => onEndpoint(
      endpoint.url,
      endpoint.pubKeySet?.pubKey,
      endpoint.pubKeySet?.auth,
    ),
    onRegistrationFailed: (reason, _) => onRegistrationFailed(reason.name),
    onUnregistered: (_) => onUnregistered(),
    onMessage: (message, _) => onMessage(message.content, message.decrypted),
  );

  @override
  Future<List<String>> distributors() => up.UnifiedPush.getDistributors();

  @override
  Future<void> saveDistributor(String distributor) =>
      up.UnifiedPush.saveDistributor(distributor);

  @override
  Future<void> register({String? vapid}) =>
      up.UnifiedPush.register(vapid: vapid);

  @override
  Future<void> unregister() => up.UnifiedPush.unregister();
}

/// The phone's notification channels and notifications, behind one interface.
abstract interface class PushNotifications {
  /// Initializes the notifier and registers [onTap] for a notification the
  /// person taps while the app runs.
  Future<void> initialize(void Function(PushTap tap) onTap);

  /// The notification that launched the app, or null.
  Future<PushTap?> launchTap();

  /// Whether notifications are allowed for this app on the phone.
  Future<bool> enabled();

  /// Asks the person, and answers whether they allowed them.
  Future<bool> requestPermission();

  /// Creates one channel per event kind, so the person can mute a kind in
  /// Android's own settings.
  Future<void> createChannels();

  /// Shows one notification in [channel], tagged [tag] so a repeat replaces it
  /// rather than stacking beside it.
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
  });
}

class _LocalNotifications implements PushNotifications {
  final _plugin = FlutterLocalNotificationsPlugin();
  Future<void>? _initialized;

  AndroidFlutterLocalNotificationsPlugin? get _android => _plugin
      .resolvePlatformSpecificImplementation<
        AndroidFlutterLocalNotificationsPlugin
      >();

  @override
  Future<void> initialize(void Function(PushTap tap) onTap) =>
      _initialized ??= _plugin
          .initialize(
            settings: const InitializationSettings(
              android: AndroidInitializationSettings('@mipmap/ic_launcher'),
            ),
            onDidReceiveNotificationResponse: (response) {
              final tap = _tapOf(response);
              if (tap != null) onTap(tap);
            },
          )
          .then((_) {});

  static PushTap? _tapOf(NotificationResponse? response) {
    final payload = response?.payload;
    if (payload == null || payload.isEmpty) return null;
    final action = response?.actionId;
    return (
      payload: payload,
      action: action == null || action.isEmpty ? null : action,
    );
  }

  @override
  Future<PushTap?> launchTap() async {
    final details = await _plugin.getNotificationAppLaunchDetails();
    if (details == null || !details.didNotificationLaunchApp) return null;
    return _tapOf(details.notificationResponse);
  }

  @override
  Future<bool> enabled() async =>
      await _android?.areNotificationsEnabled() ?? false;

  @override
  Future<bool> requestPermission() async =>
      await _android?.requestNotificationsPermission() ?? false;

  @override
  Future<void> createChannels() async {
    final android = _android;
    if (android == null) return;
    for (final channel in pushChannels) {
      await android.createNotificationChannel(
        AndroidNotificationChannel(
          channel.id,
          channel.name,
          description: channel.description,
          importance: Importance.high,
        ),
      );
    }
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
    final channelOf = pushChannels.firstWhere(
      (candidate) => candidate.id == channel,
      orElse: () => pushChannels.first,
    );
    await _initialized;
    await createChannels();
    await _plugin.show(
      id: id,
      title: title,
      body: body,
      notificationDetails: NotificationDetails(
        android: AndroidNotificationDetails(
          channelOf.id,
          channelOf.name,
          channelDescription: channelOf.description,
          importance: Importance.high,
          priority: Priority.high,
          tag: tag,
          actions: [
            for (final label in actions)
              AndroidNotificationAction(label, label, showsUserInterface: true),
          ],
          groupKey: groupKey,
          setAsGroupSummary: groupSummary,
          groupAlertBehavior: groupChildren
              ? GroupAlertBehavior.children
              : GroupAlertBehavior.all,
        ),
      ),
      payload: payload,
    );
  }
}

/// The phone's push adapter: UnifiedPush through a distributor, and Android
/// notifications in one channel per event kind (native apps 4, tasks 2-3).
class AndroidPushAdapter implements PushAdapter {
  AndroidPushAdapter({
    UnifiedPushConnector? connector,
    PushNotifications? notifications,
    PreferenceStore? store,
  }) : _connector = connector ?? const _PluginConnector(),
       _notifications = notifications ?? _LocalNotifications(),
       _preferences = store;

  final UnifiedPushConnector _connector;
  final PushNotifications _notifications;

  /// Where this device remembers one destination ID per host. Null keeps them
  /// in memory for this process only, which a test does.
  final PreferenceStore? _preferences;

  static const _devicePrefix = 'push.device.';

  PushSupport _support = PushSupport.unsupported;
  PushPermission _permission = PushPermission.unknown;
  bool _initialized = false;
  bool _registered = false;

  /// The endpoint the connector last reported, on this phone.
  PushSubscriptionData? _endpoint;

  /// A subscribe in flight, waiting for the connector's new endpoint or its
  /// refusal. It always completes with a value so that a refusal during
  /// `register` is never an unhandled error on a future nobody listens to
  /// yet.
  Completer<({PushSubscriptionData? subscription, String? reason})>?
  _subscribing;

  /// Why the last registration was refused, in the connector's own words.
  String? _registrationFailure;

  final _deviceIds = <String, String>{};
  Future<void>? _presenting;

  Future<void> Function(PushSubscriptionData subscription)? _onEndpoint;
  void Function(List<int> content, bool decrypted)? _onMessage;
  void Function(PushTap tap)? _onTap;

  @override
  PushPlatform get platform => PushPlatform.phone;

  @override
  PushSupport get support => _support;

  @override
  PushPermission get permission => _permission;

  Future<void> _initialize() async {
    if (_initialized) return;
    _initialized = true;
    try {
      await _connector.initialize(
        onEndpoint: (url, pubKey, auth) {
          if (pubKey == null || auth == null) return;
          final subscription = PushSubscriptionData(
            endpoint: url,
            p256dh: pubKey,
            auth: auth,
          );
          _endpoint = subscription;
          _registrationFailure = null;
          final waiting = _subscribing;
          _subscribing = null;
          if (waiting != null && !waiting.isCompleted) {
            waiting.complete((subscription: subscription, reason: null));
          }
          final notify = _onEndpoint;
          if (notify != null) unawaited(notify(subscription));
        },
        onRegistrationFailed: (reason) {
          _registrationFailure = reason;
          // An endpoint from a registration that failed is not deliverable: it
          // is not handed back as if the registration had answered it.
          _endpoint = null;
          final waiting = _subscribing;
          _subscribing = null;
          if (waiting != null && !waiting.isCompleted) {
            waiting.complete((subscription: null, reason: reason));
          }
        },
        onUnregistered: () {
          _endpoint = null;
          _registered = false;
        },
        onMessage: (content, decrypted) {
          _onMessage?.call(content, decrypted);
        },
      );
    } catch (_) {
      _initialized = false;
      rethrow;
    }
  }

  @override
  Future<void> check() async {
    try {
      await _initialize();
      final distributors = await _connector.distributors();
      _support = distributors.isEmpty
          ? PushSupport.needsDistributor
          : PushSupport.available;
      // A distributor the app already registered with is registered at every
      // start, so it keeps delivering the messages this app was enabled for.
      if (_support == PushSupport.available && !_registered) {
        _registered = true;
        try {
          await _connector.register();
        } catch (_) {
          _registered = false;
          _support = PushSupport.needsDistributor;
        }
      }
    } on MissingPluginException {
      _support = PushSupport.needsDistributor;
    } catch (_) {
      _support = PushSupport.needsDistributor;
    }
    try {
      _permission = await _notifications.enabled()
          ? PushPermission.granted
          : PushPermission.prompt;
    } catch (_) {
      _permission = PushPermission.unknown;
    }
  }

  @override
  Future<PushPermission> requestPermission() async {
    try {
      _permission = await _notifications.requestPermission()
          ? PushPermission.granted
          : PushPermission.denied;
    } catch (_) {
      _permission = PushPermission.unknown;
    }
    return _permission;
  }

  @override
  Future<PushSubscriptionData?> current() async => _endpoint;

  @override
  Future<PushSubscriptionData> subscribe(String applicationServerKey) async {
    await _initialize();
    if (_support != PushSupport.available) {
      throw StateError('No UnifiedPush distributor is installed.');
    }
    final pending =
        Completer<({PushSubscriptionData? subscription, String? reason})>();
    _subscribing = pending;
    _registrationFailure = null;
    _registered = true;
    try {
      await _connector.register(
        vapid: applicationServerKey.isEmpty ? null : applicationServerKey,
      );
    } catch (_) {
      _registered = false;
      _endpoint = null;
      _registrationFailure ??= 'the distributor refused';
      final waiting = _subscribing;
      _subscribing = null;
      if (waiting != null && !waiting.isCompleted) {
        waiting.complete((subscription: null, reason: _registrationFailure));
      }
    }
    // The connector answers with an endpoint through the callback; a
    // distributor that already holds one may answer it only after `register`
    // returns.
    final waiting = _subscribing;
    _subscribing = null;
    final ({PushSubscriptionData? subscription, String? reason}) answer;
    if (waiting != null) {
      answer = await waiting.future.timeout(
        const Duration(seconds: 30),
        onTimeout: () => (subscription: _endpoint, reason: null),
      );
    } else {
      answer = (subscription: _endpoint, reason: _registrationFailure);
    }
    final subscription = answer.subscription;
    if (subscription != null) return subscription;
    throw StateError(
      'The distributor refused registration: '
      '${answer.reason ?? 'it gave no endpoint'}.',
    );
  }

  @override
  Future<void> unsubscribe() async {
    try {
      await _connector.unregister();
    } catch (_) {
      // Nothing was registered to drop; the daemon's row is removed all the
      // same.
    }
    _endpoint = null;
    _registered = false;
  }

  @override
  String? deviceId(String host) {
    final stored = _preferences?.read('$_devicePrefix$host');
    if (stored != null && stored.isNotEmpty) return stored;
    return _deviceIds[host];
  }

  @override
  void rememberDeviceId(String host, String? id) {
    final key = '$_devicePrefix$host';
    if (id == null || id.isEmpty) {
      _deviceIds.remove(host);
      // The store has no delete: an empty value reads as no ID.
      _preferences?.write(key, '');
    } else {
      _deviceIds[host] = id;
      _preferences?.write(key, id);
    }
  }

  @override
  void listen({
    required Future<void> Function(PushSubscriptionData subscription)
    onEndpoint,
    required void Function(List<int> content, bool decrypted) onMessage,
    required void Function(PushTap tap) onTap,
  }) {
    _onEndpoint = onEndpoint;
    _onMessage = onMessage;
    _onTap = onTap;
    _presenting ??= () async {
      try {
        await _notifications.initialize((tap) => _onTap?.call(tap));
        await _notifications.createChannels();
      } catch (_) {
        // A platform that cannot show notifications still receives messages;
        // nothing is drawn for them.
      }
    }();
  }

  @override
  Future<void> show(
    PushDelivery delivery, {
    required String channel,
    String? group,
  }) async {
    await _presenting;
    try {
      final grouped = group != null && group.isNotEmpty;
      final groupKey = grouped ? 'host:$group' : null;
      await _notifications.show(
        id: pushNotificationId(delivery.tag),
        channel: channel,
        title: delivery.title,
        body: delivery.body,
        payload: delivery.url,
        tag: delivery.tag,
        actions: delivery.actions,
        groupKey: groupKey,
      );
      if (!grouped) return;
      final uri = Uri.tryParse(delivery.url);
      final origin = uri == null || uri.host.isEmpty
          ? ''
          : '${uri.scheme}://${uri.authority}';
      await _notifications.show(
        id: pushNotificationId('group:$group'),
        channel: channel,
        title: group,
        body: '',
        payload: origin.isEmpty ? delivery.url : '$origin/now',
        tag: 'group:$group',
        groupKey: groupKey,
        groupSummary: true,
        groupChildren: true,
      );
    } catch (_) {
      // A notification that cannot be shown is dropped: the daemon's record
      // of the ask is still in the app when it is next opened.
    }
  }

  @override
  Future<PushTap?> launchTap() async {
    await _presenting;
    try {
      return await _notifications.launchTap();
    } catch (_) {
      return null;
    }
  }
}
