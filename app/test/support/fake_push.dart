import 'package:marshal_app/src/client/push.dart';

/// A browser a test drives: the capability it reports, the permission the
/// person gives, the subscription it makes, and — for the phone's adapter —
/// what a new endpoint, a message and a tap do.
///
/// It is a fake because a test has no browser, no distributor, no push service
/// and no worker; what is being checked here is what the Studio does with each
/// answer, which is exactly what the adapter's interface carries.
class FakePush implements PushAdapter {
  FakePush({
    this.support = PushSupport.available,
    this.platform = PushPlatform.browser,
    this._permission = PushPermission.prompt,
    this.answer = PushPermission.granted,
  });

  /// What this device can do.
  @override
  PushSupport support;

  /// Which platform this adapter speaks for.
  @override
  PushPlatform platform;

  /// The permission it holds now.
  PushPermission _permission;

  /// What the person answers when asked.
  PushPermission answer;

  /// The subscription this device made, once it has one.
  PushSubscriptionData? subscription;

  /// How many times the person was asked.
  int permissionRequests = 0;

  /// Whether this device's subscription was dropped.
  bool unsubscribed = false;

  /// The application server key the page last subscribed with.
  String? lastKey;

  /// How many times the platform was asked what it can do.
  int checks = 0;

  /// One destination ID per host, as the real adapter keeps them.
  final _deviceIds = <String, String>{};

  /// The callbacks [listen] registered.
  Future<void> Function(PushSubscriptionData subscription)? onEndpoint;
  void Function(List<int> content, bool decrypted)? onMessage;
  void Function(PushTap tap)? onTap;

  /// Each notification [show] showed, in the channel and with the words.
  final shown = <({String channel, String? group, PushDelivery delivery})>[];

  /// The tap [launchTap] answers, when the app was launched by a tap.
  PushTap? launch;

  @override
  PushPermission get permission => _permission;

  @override
  Future<PushPermission> requestPermission() async {
    permissionRequests++;
    _permission = answer;
    return answer;
  }

  @override
  Future<PushSubscriptionData?> current() async => subscription;

  @override
  Future<PushSubscriptionData> subscribe(String applicationServerKey) async {
    lastKey = applicationServerKey;
    final made = PushSubscriptionData(
      endpoint: 'https://push.example.net/send/this-device',
      p256dh: 'p256dh-key',
      auth: 'auth-secret',
    );
    subscription = made;
    return made;
  }

  @override
  Future<void> unsubscribe() async {
    unsubscribed = true;
    subscription = null;
  }

  @override
  String? deviceId(String host) => _deviceIds[host];

  @override
  void rememberDeviceId(String host, String? id) {
    if (id == null) {
      _deviceIds.remove(host);
    } else {
      _deviceIds[host] = id;
    }
  }

  @override
  Future<void> check() async {
    checks++;
  }

  @override
  void listen({
    required Future<void> Function(PushSubscriptionData subscription)
    onEndpoint,
    required void Function(List<int> content, bool decrypted) onMessage,
    required void Function(PushTap tap) onTap,
  }) {
    this.onEndpoint = onEndpoint;
    this.onMessage = onMessage;
    this.onTap = onTap;
  }

  @override
  Future<void> show(
    PushDelivery delivery, {
    required String channel,
    String? group,
  }) async {
    shown.add((channel: channel, group: group, delivery: delivery));
  }

  @override
  Future<PushTap?> launchTap() async => launch;
}
