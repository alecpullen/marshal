import 'preference_store.dart';

import 'push_io.dart' if (dart.library.js_interop) 'push_web.dart' as impl;

// Device notifications (docs/remote-studio/plans/05-notifications.md, task 2;
// docs/native-apps/design.md, D4).
//
// A browser makes its own push subscription through the Push API, and the phone
// asks a UnifiedPush distributor for one (native apps 4, task 2). Both answer
// this one interface: the implementation is chosen when the app is compiled — a
// browser gets `push_web.dart`, a phone gets the UnifiedPush adapter, and a
// desktop Studio gets the stub that reports it cannot — the same conditional
// import `preference_store` and `transport` use.
//
// Nothing here logs an endpoint or a key: a subscription's endpoint is a
// credential, and its auth secret is one.

/// What this device can do about notifications, before anything is asked of
/// the person.
enum PushSupport {
  /// This device can make a subscription: the browser has the Push API and
  /// service workers, the page is a secure context, and (on iOS) it is a Home
  /// Screen app; the phone has a UnifiedPush distributor installed.
  available,

  /// iOS or iPadOS in a browser tab: WebKit only offers Web Push to an app
  /// added to the Home Screen (https://webkit.org/blog/13878/), so the screen
  /// shows those instructions instead of an enable button.
  needsInstall,

  /// No UnifiedPush distributor is installed on this phone (native apps 4,
  /// task 2). The screen names ntfy as one and offers no enable action.
  needsDistributor,

  /// The page is not a secure context, so a service worker cannot be
  /// registered at all.
  insecureContext,

  /// The browser has no Push API: an older browser, or one that removed it.
  unsupported,
}

/// Which platform this app's push adapter speaks for, so a screen can word its
/// states for a browser or for a phone.
enum PushPlatform { browser, phone }

/// The permission the person has given this app.
enum PushPermission { granted, denied, prompt, unknown }

/// One subscription this device made: its push resource and the two keys the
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

/// One notification the daemon sent this device (native apps 4, task 3): what
/// `web/bridge/webpush.go` calls its `pushPayload`. The words are the
/// daemon's own, clipped there; the link is absolute at the daemon's public
/// origin, so this device can tell which host it is for.
class PushDelivery {
  const PushDelivery({
    required this.title,
    required this.body,
    required this.url,
    required this.tag,
    this.actions = const [],
  });

  final String title;
  final String body;
  final String url;

  /// The stable tag: an occurrence's identity (`instance:kind:request`), or the
  /// event kind. Two notifications with one tag replace one another.
  final String tag;

  /// The choice labels the notification may show as buttons (R6 T10).
  final List<String> actions;
}

/// A tap on a notification: the link it carries, and the label of the button
/// pressed, or null for a tap on the notification itself (R6 T11).
typedef PushTap = ({String payload, String? action});

/// One channel the phone shows a kind of notification in (native apps 4,
/// task 3): the person can mute a kind in Android's own settings.
class PushChannel {
  const PushChannel(this.id, this.name, this.description);

  final String id;
  final String name;
  final String description;
}

/// The channels this app declares: one for each event the bridge names
/// (`web/bridge/notify.go`), so a person can mute a kind in Android's own
/// settings.
const pushChannels = <PushChannel>[
  PushChannel('needs_you', 'Needs you', 'An agent is waiting for an answer'),
  PushChannel('run_finished', 'Run finished', 'A plan run finished'),
  PushChannel('budget', 'Budget cap', 'A budget cap was reached'),
  PushChannel('automation', 'Automation', 'An automation ran'),
  PushChannel('watch_fired', 'Watch fired', 'A watch tripped'),
  PushChannel(
    'network_block',
    'Network block',
    'An agent tried to reach a blocked host',
  ),
];

/// The channel a notification tagged [tag] is shown in.
///
/// The tag is an occurrence ID (`instance:kind:request`) for an ask that needs
/// the person, which is the same channel as `needs_you`; otherwise it is the
/// event kind itself. A tag this build does not know — a test's, or one from a
/// newer bridge — shares the `needs_you` channel rather than being hidden.
String pushChannelOf(String tag) {
  if (tag.split(':').length == 3) return 'needs_you';
  for (final channel in pushChannels) {
    if (channel.id == tag) return channel.id;
  }
  return 'needs_you';
}

/// The notification ID for a notification tagged [tag]: the same tag always
/// hashes to the same ID, so a repeat replaces the notification instead of
/// stacking one beside it.
int pushNotificationId(String tag) {
  var hash = 0x811c9dc5;
  for (final unit in tag.codeUnits) {
    hash ^= unit;
    hash = (hash * 0x01000193) & 0xffffffff;
  }
  return hash;
}

/// What this device can do about push, behind one interface.
abstract interface class PushAdapter {
  /// What this device can do, before anything is asked of the person.
  PushSupport get support;

  /// Which platform this adapter speaks for.
  PushPlatform get platform;

  /// The permission this app already holds.
  PushPermission get permission;

  /// Asks the person, and answers what they said.
  Future<PushPermission> requestPermission();

  /// The subscription this device already holds, or null.
  Future<PushSubscriptionData?> current();

  /// Makes a subscription with the daemon's application server key, answering
  /// the subscription it made. [applicationServerKey] is base64url,
  /// uncompressed P-256, as GET /api/push reported it.
  Future<PushSubscriptionData> subscribe(String applicationServerKey);

  /// Drops this device's subscription.
  Future<void> unsubscribe();

  /// The opaque destination ID this device remembers for [host] from a
  /// previous enable, so a renewal updates that device rather than adding a
  /// second one.
  String? deviceId(String host);

  /// Remembers (or, with null, forgets) this device's destination ID for
  /// [host].
  void rememberDeviceId(String host, String? id);

  /// Asks the platform again what this device can do: a phone's distributor
  /// is a platform call, and a browser's capability is the page's own.
  Future<void> check();

  /// Starts listening for what the platform delivers without being asked: a
  /// phone's distributor reports a new endpoint, each decrypted message and
  /// each tap on a notification through this. A browser's worker shows the
  /// notifications and opens the page, so it registers nothing here.
  void listen({
    required Future<void> Function(PushSubscriptionData subscription)
    onEndpoint,
    required void Function(List<int> content, bool decrypted) onMessage,
    required void Function(PushTap tap) onTap,
  });

  /// Shows [delivery] as a notification in [channel], grouped under [group]
  /// when one is given. A browser's worker and a desktop Studio show their
  /// own, so they do nothing here.
  Future<void> show(
    PushDelivery delivery, {
    required String channel,
    String? group,
  });

  /// The notification that launched the app, when one did: a tap on a
  /// notification that started the app is read here, before the shell is
  /// drawn.
  Future<PushTap?> launchTap();
}

/// This build's adapter: a browser's, a phone's, or null where the Studio has
/// no Web Push at all (the desktop Studio).
PushAdapter? openPushAdapter({PreferenceStore? preferences}) =>
    impl.openPushAdapter(preferences: preferences);
