import 'dart:convert';
import 'dart:js_interop';
import 'dart:js_interop_unsafe';
import 'dart:typed_data';

import 'package:web/web.dart' as web;

import 'preference_store.dart';
import 'push.dart';

// The browser's Web Push adapter (docs/remote-studio/plans/05-notifications.md,
// task 2). This is the only file in the app that names a browser API for
// notifications; `push.dart` is the interface everything else sees.
//
// What it does:
//
//   - reports what this browser can do, including the iOS/iPadOS rule that Web
//     Push exists only for an app added to the Home Screen;
//   - registers `push-service-worker.js`, which sits beside index.html in the
//     build, at a scope below its own directory so it never takes the
//     Studio's pages from whatever else registered a worker;
//   - subscribes with the daemon's application server key and answers the
//     subscription's endpoint and keys;
//   - remembers the opaque destination ID the daemon assigned, in this page's
//     local storage, so a renewal updates that device rather than adding a
//     second one.
//
// The subscription's endpoint and keys are credentials: they are handed to the
// daemon and never logged, never put in a URL, and never kept in storage.

/// The browser's adapter.
PushAdapter openPushAdapter({PreferenceStore? preferences}) =>
    const PushWebAdapter();

class PushWebAdapter implements PushAdapter {
  const PushWebAdapter();

  /// Where this browser remembers the daemon's opaque destination ID for one
  /// host. It is per host because every daemon holds its own row for this
  /// device, and a renewal updates the row on the host it was enabled on.
  static const _devicePrefix = 'marshal:studio:push-device:';

  /// Where the worker sits, relative to the page: beside index.html, so a
  /// Studio served under a base href keeps to it.
  static const _workerPath = 'push-service-worker.js';

  /// The worker's scope, below its own directory. A worker that scoped the
  /// whole app would take the Studio's pages from whatever else registered one
  /// and would have to answer their fetches, and this one never does.
  static const _workerScope = 'push/';

  @override
  PushPlatform get platform => PushPlatform.browser;

  @override
  PushSupport get support {
    if (!web.window.isSecureContext) return PushSupport.insecureContext;
    if (_needsHomeScreenInstall) return PushSupport.needsInstall;
    final navigator = web.window.navigator;
    // Every one of these is required to subscribe; a browser missing one has no
    // Web Push at all.
    if (!navigator.has('serviceWorker') ||
        !globalContext.has('PushManager') ||
        !globalContext.has('Notification')) {
      return PushSupport.unsupported;
    }
    return PushSupport.available;
  }

  @override
  PushPermission get permission => _permissionOf(web.Notification.permission);

  @override
  Future<PushPermission> requestPermission() async {
    final result = await web.Notification.requestPermission().toDart;
    return _permissionOf(result.toDart);
  }

  @override
  Future<PushSubscriptionData?> current() async {
    final registration = await _registration();
    final subscription = await registration.pushManager
        .getSubscription()
        .toDart;
    if (subscription == null) return null;
    return _dataOf(subscription);
  }

  @override
  Future<PushSubscriptionData> subscribe(String applicationServerKey) async {
    final registration = await _registration();
    final key = _decodeKey(applicationServerKey);
    final options = web.PushSubscriptionOptionsInit(
      userVisibleOnly: true,
      applicationServerKey: key.toJS,
    );
    final subscription = await registration.pushManager
        .subscribe(options)
        .toDart;
    return _dataOf(subscription);
  }

  @override
  Future<void> unsubscribe() async {
    try {
      final registration = await web.window.navigator.serviceWorker
          .getRegistration(_scopeURL())
          .toDart;
      final subscription = await registration?.pushManager
          .getSubscription()
          .toDart;
      await subscription?.unsubscribe().toDart;
    } catch (_) {
      // A browser that refuses to reach its own registration has nothing
      // subscribed that this page could drop; the daemon's remove still runs.
    }
  }

  @override
  String? deviceId(String host) {
    try {
      return web.window.localStorage.getItem('$_devicePrefix$host');
    } catch (_) {
      return null;
    }
  }

  @override
  void rememberDeviceId(String host, String? id) {
    try {
      if (id == null) {
        web.window.localStorage.removeItem('$_devicePrefix$host');
      } else {
        web.window.localStorage.setItem('$_devicePrefix$host', id);
      }
    } catch (_) {
      // Storage this page may not write keeps nothing: the device still works
      // for this visit, and a later renewal will register a second row.
    }
  }

  @override
  Future<void> check() async {
    // The page's capability is read synchronously by `support`; there is
    // nothing to ask the browser again.
  }

  @override
  void listen({
    required Future<void> Function(PushSubscriptionData subscription)
    onEndpoint,
    required void Function(List<int> content, bool decrypted) onMessage,
    required void Function(PushTap tap) onTap,
  }) {
    // The service worker shows notifications and opens the page on a tap; the
    // page itself hears nothing from the browser.
  }

  @override
  Future<void> show(
    PushDelivery delivery, {
    required String channel,
    String? group,
  }) async {
    // The service worker shows the notification, in the browser's own channel.
  }

  @override
  Future<PushTap?> launchTap() async => null;

  /// Answers the worker's registration, registering it when the page has none.
  Future<web.ServiceWorkerRegistration> _registration() async {
    final container = web.window.navigator.serviceWorker;
    final scope = _scopeURL();
    final held = await container.getRegistration(scope).toDart;
    if (held != null) return held;
    final script = Uri.parse(web.document.baseURI)
        .resolve(_workerPath)
        .toString();
    return container
        .register(script.toJS, web.RegistrationOptions(scope: scope))
        .toDart;
  }

  /// The worker's scope, resolved against the page's base href so a Studio
  /// served under a subpath stays there.
  String _scopeURL() =>
      Uri.parse(web.document.baseURI).resolve(_workerScope).toString();

  /// Whether this is iOS or iPadOS in a browser tab, where WebKit offers Web
  /// Push only to an app added to the Home Screen.
  bool get _needsHomeScreenInstall {
    final navigator = web.window.navigator;
    final agent = navigator.userAgent;
    final ios =
        agent.contains('iPhone') ||
        agent.contains('iPad') ||
        agent.contains('iPod') ||
        // iPadOS 13 and later report themselves as a Mac with touch.
        (agent.contains('Macintosh') && navigator.maxTouchPoints > 1);
    if (!ios) return false;
    return !web.window.matchMedia('(display-mode: standalone)').matches;
  }

  /// One subscription's endpoint and keys, with the keys in the base64url the
  /// daemon takes.
  PushSubscriptionData _dataOf(web.PushSubscription subscription) {
    final p256dh = subscription.getKey('p256dh');
    final auth = subscription.getKey('auth');
    if (p256dh == null || auth == null) {
      throw StateError('the browser made a subscription with no keys');
    }
    return PushSubscriptionData(
      endpoint: subscription.endpoint,
      p256dh: _base64Url(p256dh.toDart.asUint8List()),
      auth: _base64Url(auth.toDart.asUint8List()),
    );
  }

  /// Decodes the daemon's application server key to the octets the Push API
  /// takes. It is base64url, and may arrive without padding.
  Uint8List _decodeKey(String applicationServerKey) {
    final padded = applicationServerKey.replaceAll('=', '');
    final remainder = padded.length % 4;
    final complete = remainder == 0
        ? padded
        : padded.padRight(padded.length + 4 - remainder, '=');
    return base64Url.decode(complete);
  }

  static PushPermission _permissionOf(String permission) =>
      switch (permission) {
        'granted' => PushPermission.granted,
        'denied' => PushPermission.denied,
        'default' => PushPermission.prompt,
        _ => PushPermission.unknown,
      };
}

/// base64url without padding, which is the form the daemon stores.
String _base64Url(Uint8List bytes) =>
    base64Url.encode(bytes).replaceAll('=', '');
