import 'push_io.dart' if (dart.library.js_interop) 'push_web.dart' as impl;

// Device notifications (docs/remote-studio/plans/05-notifications.md, task 2).
//
// The browser is the only thing that can make a push subscription, so the
// Studio asks it through this interface. The implementation is chosen when the
// app is compiled — a browser gets `push_web.dart`, everything else gets the
// stub that reports it cannot — the same conditional import `preference_store`
// and `transport` use.
//
// Nothing here logs an endpoint or a key: a subscription's endpoint is a
// credential, and its auth secret is one.

/// What this browser can do about notifications, before anything is asked of
/// the person.
enum PushSupport {
  /// The browser can make a subscription: it has the Push API and service
  /// workers, the page is a secure context, and (on iOS) it is a Home Screen
  /// app.
  available,

  /// iOS or iPadOS in a browser tab: WebKit only offers Web Push to an app
  /// added to the Home Screen (https://webkit.org/blog/13878/), so the screen
  /// shows those instructions instead of an enable button.
  needsInstall,

  /// The page is not a secure context, so a service worker cannot be
  /// registered at all.
  insecureContext,

  /// The browser has no Push API: an older browser, or one that removed it.
  unsupported,
}

/// The permission the person has given this site.
enum PushPermission {
  granted,
  denied,
  prompt,
  unknown,
}

/// One subscription this browser made: its push resource and the two keys the
/// daemon encrypts to. These are credentials; they are handed to the daemon
/// once and never logged.
class PushSubscriptionData {
  const PushSubscriptionData({
    required this.endpoint,
    required this.p256dh,
    required this.auth,
  });

  final String endpoint;

  /// The subscription's public key, base64url, uncompressed P-256.
  final String p256dh;

  /// The subscription's authentication secret, base64url, 16 octets.
  final String auth;
}

/// What this device can do about Web Push, behind one interface.
abstract interface class PushAdapter {
  /// What the browser can do, before anything is asked of the person.
  PushSupport get support;

  /// The permission this site already holds.
  PushPermission get permission;

  /// Asks the person, and answers what they said.
  Future<PushPermission> requestPermission();

  /// The subscription this browser already holds, or null.
  Future<PushSubscriptionData?> current();

  /// Subscribes with the daemon's application server key, answering the
  /// subscription it made. [applicationServerKey] is base64url, uncompressed
  /// P-256, as GET /api/push reported it.
  Future<PushSubscriptionData> subscribe(String applicationServerKey);

  /// Drops this browser's subscription.
  Future<void> unsubscribe();

  /// The opaque destination ID this browser remembers from a previous enable,
  /// so a renewal updates that device rather than adding a second one.
  String? deviceId();

  /// Remembers (or, with null, forgets) this browser's destination ID.
  void rememberDeviceId(String? id);
}

/// This build's adapter: the browser's, or null where a window has no Web Push
/// at all (the desktop Studio).
PushAdapter? openPushAdapter() => impl.openPushAdapter();
