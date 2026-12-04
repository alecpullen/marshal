import 'package:marshal_app/src/client/push.dart';

/// A browser a test drives: the capability it reports, the permission the
/// person gives, and the subscription it makes.
///
/// It is a fake because a test has no browser, no push service and no worker;
/// what is being checked here is what the Studio does with each answer, which
/// is exactly what the adapter's interface carries.
class FakePush implements PushAdapter {
  FakePush({
    this.support = PushSupport.available,
    this._permission = PushPermission.prompt,
    this.answer = PushPermission.granted,
  });

  /// What this browser can do.
  @override
  PushSupport support;

  /// The permission it holds now.
  PushPermission _permission;

  /// What the person answers when asked.
  PushPermission answer;

  /// The subscription this browser made, once it has one.
  PushSubscriptionData? subscription;

  /// How many times the person was asked.
  int permissionRequests = 0;

  /// Whether this browser's subscription was dropped.
  bool unsubscribed = false;

  /// The application server key the page last subscribed with.
  String? lastKey;

  String? _deviceId;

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
  String? deviceId() => _deviceId;

  @override
  void rememberDeviceId(String? id) {
    _deviceId = id;
  }
}
