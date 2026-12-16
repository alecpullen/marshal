// The one field assigned from a parameter that has no private named formal:
// Dart has no private named parameter.
// ignore_for_file: prefer_initializing_formals

import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart';
import '../client/push.dart';
import '../client/transport.dart';
import 'fleet_store.dart' show describeFailure;
import 'section_model.dart';

// The contract types this section's rows and outcomes are made of, so a screen
// under `lib/src/ui/` reads them through the model and never imports `client/`
// (test/boundary_test.dart).
export '../client/contract.g.dart'
    show NotifyEvent, NotifyTestState, NotifyTestTarget, PushConfig, PushDevice;
export '../client/push.dart'
    show PushPermission, PushPlatform, PushSupport;

/// One event filter a destination can subscribe to, and the words the screen
/// uses for it. The list comes from the contract's `NotifyEvent`, so the
/// Studio never keeps a second copy of the bridge's vocabulary.
@immutable
class NotifyEventChoice {
  const NotifyEventChoice(this.event, this.label);

  final NotifyEvent event;

  /// The wire text the bridge stores.
  String get wire => event.wire;

  /// What the filter is called on the screen.
  final String label;

  @override
  bool operator ==(Object other) =>
      other is NotifyEventChoice && other.event == event;

  @override
  int get hashCode => event.hashCode;
}

/// The event filters Notifications offers, in the bridge's order.
const notifyEventChoices = <NotifyEventChoice>[
  NotifyEventChoice(NotifyEvent.notifyEventNeedsYou, 'Needs you'),
  NotifyEventChoice(NotifyEvent.notifyEventRunFinished, 'Run finished'),
  NotifyEventChoice(NotifyEvent.notifyEventBudget, 'Budget cap'),
  NotifyEventChoice(NotifyEvent.notifyEventAutomation, 'Automation ran'),
  NotifyEventChoice(NotifyEvent.notifyEventWatchFired, 'Watch fired'),
  NotifyEventChoice(NotifyEvent.notifyEventNetworkBlock, 'Request blocked'),
];

/// A failure the person made, in words: a destination with no events.
@immutable
class NotifyValueError implements Exception {
  const NotifyValueError(this.message);

  final String message;

  @override
  String toString() => message;
}

/// Whether the bridge holds a signing secret for a destination's reference.
///
/// The Studio shows only this: a reference names a value that has no route out
/// of the bridge, so "configured" is the whole of what a screen may say.
enum NotifySecretState {
  /// The destination is unsigned.
  unsigned,

  /// The bridge holds a value at the reference.
  configured,

  /// The bridge answered, and holds nothing at that reference.
  missing,

  /// The secrets backend did not answer, so the bridge cannot say.
  unknown,
}

/// What one destination's last test came to, as the screen words it. A failed
/// target is never called delivered: the bridge knows a receiver answered 2xx,
/// and nothing more.
String notifyTestStateWord(NotifyTestState state) => switch (state) {
  NotifyTestState.notifyTestAccepted => 'Accepted by the receiver',
  NotifyTestState.notifyTestFailed => 'Failed',
  NotifyTestState.notifyTestQueued || NotifyTestState.unknown => 'Queued',
};

/// What Notifications can offer the device this Studio is open on
/// (docs/remote-studio/plans/05-notifications.md, task 2).
///
/// The screen shows one of these, and only the states that can act offer a
/// button: a person on an iOS tab is told how to install the app rather than
/// given a control that cannot work.
enum DeviceNotificationsState {
  /// This build has no browser to subscribe with: the desktop Studio.
  unavailable,

  /// The daemon cannot deliver Web Push: it has no sender, or its secret store
  /// cannot keep the application key. The reason is the daemon's own words.
  daemonUnavailable,

  /// The page is not a secure context, so no service worker can be registered.
  insecureContext,

  /// The browser has no Push API at all.
  unsupported,

  /// iOS or iPadOS in a browser tab: WebKit offers Web Push only to an app
  /// added to the Home Screen.
  needsInstall,

  /// No UnifiedPush distributor is installed on this phone (native apps 4,
  /// task 2). Nothing can be enabled until one such as ntfy is installed, so
  /// the screen names one and offers no enable action.
  needsDistributor,

  /// The browser refused notifications for this site. Nothing was registered,
  /// and the way back is the browser's own site settings.
  permissionDenied,

  /// This device can be enabled; that is the enable action.
  ready,

  /// This device is subscribed.
  enabled,
}

/// One row of Notifications: a destination Marshal posts to (F7 decision 7).
///
/// The row carries what the list and the detail edit. A row with an empty
/// [id] is one the bridge does not hold yet: a save creates it and the bridge
/// assigns the id.
@immutable
class NotifyRow {
  const NotifyRow({
    required this.id,
    required this.url,
    this.events = const [],
    this.secretRef,
    this.secret = NotifySecretState.unsigned,
    this.test,
  });

  final String id;
  final String url;

  /// The event filters the destination is subscribed to, as wire text. An
  /// empty list subscribes to nothing: the bridge posts only the kinds a
  /// destination names, which [eventsLabel] says in words.
  final List<String> events;

  /// The `vault:` reference a signing secret is read from, if any.
  final String? secretRef;

  /// Whether the bridge holds a value at [secretRef].
  final NotifySecretState secret;

  /// Where the destination's last test got to, or null before one.
  final NotifyTestTarget? test;

  bool get isNew => id.isEmpty;

  NotifyRow copyWith({
    String? id,
    String? url,
    List<String>? events,
    String? secretRef,
    bool clearSecret = false,
    NotifySecretState? secret,
    NotifyTestTarget? test,
  }) => NotifyRow(
    id: id ?? this.id,
    url: url ?? this.url,
    events: events ?? this.events,
    secretRef: clearSecret ? null : (secretRef ?? this.secretRef),
    secret: clearSecret ? NotifySecretState.unsigned : (secret ?? this.secret),
    test: test ?? this.test,
  );

  /// This row with [event] subscribed or unsubscribed, in the bridge's order.
  NotifyRow withEventToggled(String event) {
    final on = events.contains(event);
    final next = <String>[
      for (final choice in notifyEventChoices)
        if (choice.wire != event ? events.contains(choice.wire) : !on)
          choice.wire,
      // An event this build does not know is kept rather than dropped: a
      // newer bridge's filter is not this screen's to erase.
      for (final held in events)
        if (held != event &&
            !notifyEventChoices.any((choice) => choice.wire == held))
          held,
    ];
    return copyWith(events: next);
  }

  /// The event filters, in words. An empty list is not "every event": the
  /// bridge posts only the kinds a destination names, so nothing is sent.
  String get eventsLabel => events.isEmpty
      ? 'No events: nothing is sent'
      : [
          for (final choice in notifyEventChoices)
            if (events.contains(choice.wire)) choice.label,
          for (final held in events)
            if (!notifyEventChoices.any((c) => c.wire == held)) held,
        ].join(', ');

  /// The signing state, in words the row and the detail both use.
  String get secretLabel => switch (secret) {
    NotifySecretState.unsigned => 'Unsigned',
    NotifySecretState.configured => 'Signing secret configured',
    NotifySecretState.missing => 'No value at that reference',
    NotifySecretState.unknown => 'Signing secret unknown',
  };
}

/// Settings' Notifications section (F7 decision 7): the destinations Marshal
/// posts to, their event filters and signing secret, and a test that proves a
/// destination can be reached.
///
/// The bridge is authoritative: a save writes the whole list with the revision
/// this model read, so a list someone else changed is a conflict the screen
/// reloads from rather than a silent overwrite.
class NotificationsModel extends SectionModel<NotifyRow> {
  NotificationsModel(
    this._client, {
    PushAdapter? push,
    this.host = '',
    Iterable<String> Function()? peers,
  }) : _peers = peers,
       _push = push ?? openPushAdapter();

  /// A model already holding its rows, for a test or the gallery.
  NotificationsModel.fixture({
    List<NotifyWebhook> webhooks = const [],
    List<String>? secretRefs = const [],
    NotifyTestResult? test,
    PushConfig? pushConfig,
    this._push,
    this.host = '',
  }) : _client = null,
       _peers = null {
    _webhooks = webhooks;
    _secretRefs = secretRefs;
    _test = test;
    _pushConfig = pushConfig;
    replaceItems(_rows());
  }

  final BridgeClient? _client;

  /// What this device can do about Web Push, or null where it has no adapter
  /// (the desktop Studio, and every test that does not inject a fake).
  final PushAdapter? _push;

  /// The host this model is for: the daemon whose push row this device's
  /// enable action registers. `''` when a test names no host.
  final String host;

  /// Every host the app reaches, or null when this model cannot know them: a
  /// subscription is only dropped when no other host still holds this device's
  /// row (native apps 4, task 2).
  final Iterable<String> Function()? _peers;

  /// Whether this daemon can deliver Web Push, the key a browser subscribes
  /// with, and the devices it holds. Null until the first read, and when the
  /// read failed.
  PushConfig? _pushConfig;

  /// Why the last device action failed, in the bridge's own words.
  String? _pushFailure;

  /// A device action is in flight, so a second one is not offered.
  bool _pushBusy = false;

  List<NotifyWebhook> _webhooks = const [];

  /// The references the bridge holds a value for, or null when the secrets
  /// backend did not answer. Never a value.
  List<String>? _secretRefs = const [];

  /// The revision of [_webhooks] as the bridge reported it: the version this
  /// screen edits, sent back with every save.
  int _revision = 0;

  NotifyTestResult? _test;

  /// The last test this screen sent or read back, if any.
  NotifyTestResult? get test => _test;

  /// Whether the secrets backend answered, which is what says a signing secret
  /// is missing rather than unknown.
  bool get secretRefsKnown => _secretRefs != null;

  /// The references the screen offers as signing secrets: those the bridge
  /// holds, plus one this list names that the bridge no longer has, so what is
  /// configured stays visible.
  List<String> get secretRefs {
    final held = _secretRefs ?? const [];
    final named = [
      for (final webhook in _webhooks)
        if (webhook.secretRef case final ref? when !held.contains(ref)) ref,
    ];
    return [...held, ...named];
  }

  @override
  Future<List<NotifyRow>> fetch() async {
    final client = _client;
    if (client == null) return _rows();
    final config = await client.notifications();
    _webhooks = config.webhooks;
    _revision = config.revision ?? 0;
    try {
      _secretRefs = await client.secrets();
    } catch (_) {
      // A backend that does not answer leaves the signing state unknown; the
      // list itself still reads.
      _secretRefs = null;
    }
    await _loadPush(client);
    await _checkPush();
    return _rows();
  }

  /// Asks the platform what this device can do again: a phone's distributor
  /// is a platform call, so the Notifications screen has to ask before it
  /// words what can be offered (native apps 4, task 2).
  Future<void> _checkPush() async {
    try {
      await _push?.check();
    } catch (_) {
      // A platform that cannot answer leaves the capability it last reported,
      // rather than hiding the section.
    }
  }

  /// Reads the device list and whether this daemon can deliver Web Push. A
  /// bridge that does not serve the route is one where push is unavailable,
  /// not an error that hides the destinations.
  Future<void> _loadPush(BridgeClient client) async {
    try {
      _pushConfig = await client.pushConfig();
    } catch (_) {
      _pushConfig = null;
    }
  }

  // ---------------------------------------------------------------------------
  // Device notifications (docs/remote-studio/plans/05-notifications.md, task 2)
  // ---------------------------------------------------------------------------

  /// The subscriptions this daemon holds, each named by its opaque ID and the
  /// person's own name for the device. No endpoint or key is ever in here.
  List<PushDevice> get pushDevices =>
      _pushConfig?.devices ?? const <PushDevice>[];

  /// Whether this daemon can deliver Web Push at all.
  bool get pushAvailable => _pushConfig?.available ?? false;

  /// Why this daemon cannot deliver Web Push, in its own words.
  String? get pushUnavailableReason => _pushConfig?.reason;

  /// Why the last device action failed, in the bridge's own words.
  String? get pushFailure => _pushFailure;

  /// A device action is in flight, so a second is not offered.
  bool get pushBusy => _pushBusy;

  /// Which platform this device's push adapter speaks for, so the section can
  /// word its states for a browser or for a phone.
  PushPlatform get pushPlatform => _push?.platform ?? PushPlatform.browser;

  /// The device row this device remembers for [host], when it has one. The ID
  /// is opaque and is all this device keeps: the endpoint and its keys are
  /// the daemon's.
  PushDevice? get thisDevice {
    final id = _push?.deviceId(host);
    if (id == null) return null;
    for (final device in pushDevices) {
      if (device.id == id) return device;
    }
    return null;
  }

  /// Whether this device's subscription was made with an older application
  /// server key and has to be enabled again (RFC 8292 §4.2).
  bool get thisDeviceNeedsRenewal => thisDevice?.needsRenewal ?? false;

  /// What Notifications can offer this device, which is the capability check
  /// the section shows: no adapter, no daemon, no permission, an iOS tab that
  /// needs a Home Screen app, or an enable action.
  DeviceNotificationsState get deviceState {
    final push = _push;
    if (push == null) return DeviceNotificationsState.unavailable;
    // A phone with no distributor is told so ahead of the daemon's own reason:
    // nothing can be enabled until one such as ntfy is installed.
    if (push.support == PushSupport.needsDistributor) {
      return DeviceNotificationsState.needsDistributor;
    }
    if (_pushConfig == null || !_pushConfig!.available) {
      return DeviceNotificationsState.daemonUnavailable;
    }
    switch (push.support) {
      case PushSupport.insecureContext:
        return DeviceNotificationsState.insecureContext;
      case PushSupport.unsupported:
        return DeviceNotificationsState.unsupported;
      case PushSupport.needsInstall:
        return DeviceNotificationsState.needsInstall;
      case PushSupport.needsDistributor:
        return DeviceNotificationsState.needsDistributor;
      case PushSupport.available:
        break;
    }
    if (push.permission == PushPermission.denied) {
      return DeviceNotificationsState.permissionDenied;
    }
    if (thisDevice != null) return DeviceNotificationsState.enabled;
    return DeviceNotificationsState.ready;
  }

  /// Enables notifications on this device: asks the browser's permission,
  /// subscribes with the daemon's application server key, and registers the
  /// subscription under the name the person chose.
  ///
  /// A browser that already holds a destination ID sends it, so this renews
  /// that device — after a key rotation, or after the browser replaced its
  /// subscription — rather than leaving a second row behind.
  Future<void> enableThisDevice(String name) async {
    final client = _client;
    final push = _push;
    final config = _pushConfig;
    if (client == null || push == null || config == null || !config.available) {
      _pushFailure = 'Notifications cannot be enabled from this screen.';
      notifyListeners();
      return;
    }
    // The capability check gates the action: a browser that cannot subscribe
    // (an iOS tab, no Push API, no secure context) is never asked for a
    // permission it could not use.
    if (push.support != PushSupport.available) {
      _pushFailure = switch (push.support) {
        PushSupport.needsDistributor =>
          'No UnifiedPush distributor is installed, so notifications cannot '
              'be turned on. Install one such as ntfy and try again.',
        _ =>
          push.platform == PushPlatform.phone
              ? 'This phone cannot register for notifications.'
              : 'This browser cannot register for notifications.',
      };
      notifyListeners();
      return;
    }
    if (push.permission == PushPermission.denied) {
      _pushFailure = push.platform == PushPlatform.phone
          ? 'Notifications are off for this app, so nothing was registered. '
                'Allow them in the system settings and try again.'
          : 'The browser refused notifications for this site, so nothing was '
                'registered. Allow notifications in its site settings and try '
                'again.';
      notifyListeners();
      return;
    }
    final key = config.applicationServerKey ?? '';
    // The phone makes its own Web Push key pair through the distributor
    // (native apps D4), so the daemon's key is only a browser's to subscribe
    // with.
    if (key.isEmpty && push.platform != PushPlatform.phone) {
      _pushFailure = 'The daemon offered no application server key.';
      notifyListeners();
      return;
    }
    await _deviceAction(() async {
      final permission = await push.requestPermission();
      if (permission != PushPermission.granted) {
        throw StateError(
          permission == PushPermission.denied
              ? push.platform == PushPlatform.phone
                    ? 'Notifications are off for this app, so nothing was '
                          'registered. Allow them in the system settings and '
                          'try again.'
                    : 'The browser refused notifications for this site, so '
                          'nothing was registered. Allow notifications in its '
                          'site settings and try again.'
              : 'Notifications were not allowed, so nothing was registered.',
        );
      }
      final data = await push.subscribe(key);
      // A renewal keeps the events the device already heard, so subscribing
      // again after a key rotation does not reset the person's filters.
      final held = thisDevice;
      final events = held == null || held.events.isEmpty
          ? [for (final choice in notifyEventChoices) choice.wire]
          : held.events;
      final device = await client.subscribePush(
        PushRegistration(
          id: push.deviceId(host),
          subscription: PushSubscription(
            endpoint: data.endpoint,
            keys: PushKey(p256DH: data.p256dh, auth: data.auth),
          ),
          name: name,
          events: events,
        ),
      );
      push.rememberDeviceId(host, device.id);
      _pushConfig = await client.pushConfig();
    });
  }

  /// Disables one device: DELETE /api/push/subscriptions/{id}. When it is this
  /// browser, the subscription is dropped here too, so the push service stops
  /// keeping it.
  Future<void> disableDevice(String id) async {
    final client = _client;
    if (client == null) {
      _pushFailure = 'Notifications cannot be changed from this screen.';
      notifyListeners();
      return;
    }
    final push = _push;
    await _deviceAction(() async {
      await client.removePushDevice(id);
      if (push?.deviceId(host) == id) {
        push?.rememberDeviceId(host, null);
        // The distributor registration is dropped only when no other host
        // still holds a row for this device (native apps 4, task 2): turning
        // notifications off for one host leaves the others reaching it.
        if (push != null && !_anotherHostHolds(push)) {
          await push.unsubscribe();
        }
      }
      _pushConfig = await client.pushConfig();
    });
  }

  /// Whether another host still remembers this device's row, so the
  /// distributor registration has to stay.
  bool _anotherHostHolds(PushAdapter push) {
    final peers = _peers;
    if (peers == null) return false;
    for (final peer in peers()) {
      if (peer == host) continue;
      if (push.deviceId(peer) != null) return true;
    }
    return false;
  }

  /// Sends a test to one device and reads the run back once, so a target that
  /// answered already is shown as accepted rather than left queued.
  ///
  /// It goes through [_deviceAction] like every other device action, so a test
  /// that could not be sent is said beside the device rather than escaping the
  /// tap as an unhandled future.
  Future<NotifyTestResult> testDevice(String id) async {
    final client = _client;
    if (client == null) return const NotifyTestResult(sent: 0);
    await _deviceAction(() async {
      _test = await client.testPushDevice(id);
      notifyListeners();
    });
    try {
      return await _readBack();
    } catch (failure) {
      _pushFailure = describeFailure(failure);
      notifyListeners();
      return _test ?? const NotifyTestResult(sent: 0);
    }
  }

  /// Rotates the application server key. Every device then has to be enabled
  /// again, and each row says so until it is.
  Future<void> rotateApplicationKey() async {
    final client = _client;
    if (client == null) {
      _pushFailure = 'Notifications cannot be changed from this screen.';
      notifyListeners();
      return;
    }
    await _deviceAction(() async {
      _pushConfig = await client.rotatePushKey();
    });
  }

  /// Runs one device action with the busy flag set and a refusal recorded in
  /// the bridge's own words. It never throws: the screen reads [pushFailure].
  Future<void> _deviceAction(Future<void> Function() action) async {
    if (_pushBusy) return;
    _pushBusy = true;
    _pushFailure = null;
    notifyListeners();
    try {
      await action();
    } catch (failure) {
      _pushFailure = describeFailure(failure);
    } finally {
      _pushBusy = false;
      notifyListeners();
    }
  }

  @override
  Object keyOf(NotifyRow item) => item.id;

  @override
  bool isNew(NotifyRow item) => item.isNew;

  /// A new destination to add, as the section's New action opens it.
  static NotifyRow blank() => const NotifyRow(
    id: '',
    url: '',
    events: [
      'needs_you',
      'run_finished',
      'budget',
      'automation',
      'watch_fired',
      'network_block',
    ],
  );

  /// Writes this destination, and the rest of the list with it: PUT replaces
  /// the whole configuration, so the save carries every destination and the
  /// revision it read.
  @override
  Future<NotifyRow> persist(NotifyRow item) async {
    // The bridge posts only the events a destination names, so a destination
    // naming none would be stored and never used. Refusing the save says what
    // the row shows, before anything is written.
    if (item.events.isEmpty) {
      throw const NotifyValueError(
        'Choose at least one event, or remove the webhook.',
      );
    }
    final client = _client;
    if (client == null) return item;
    final next = _wireListWith(item);
    final saved = await client.saveNotifications(
      NotifyConfig(webhooks: next, revision: _revision),
    );
    _adopt(saved);
    // The bridge keeps the order it was given, so the destination this save
    // wrote is at the place this model put it.
    final index = next.indexWhere(
      (webhook) => item.isNew
          ? webhook.url == item.url.trim() &&
                webhook.secretRef == item.secretRef
          : webhook.id == item.id,
    );
    final stored = saved.webhooks.elementAtOrNull(index);
    replaceItems(_rows());
    if (stored == null) return item;
    return _rowFor(stored);
  }

  /// Removes a destination: the bridge writes the list without it, and this
  /// model drops the row the bridge answered with.
  Future<void> remove(NotifyRow item) async {
    final client = _client;
    if (client == null) {
      removed(item);
      return;
    }
    final saved = await client.saveNotifications(
      NotifyConfig(
        webhooks: [
          for (final webhook in _webhooks)
            if (webhook.id != item.id) webhook,
        ],
        revision: _revision,
      ),
    );
    _adopt(saved);
    replaceItems(_rows());
    removed(item);
  }

  /// Sends a test — to every destination, or to [webhookId] alone — and reads
  /// the run back once, so a target that answered already is shown as accepted
  /// rather than left queued.
  ///
  /// A target still queued after this needs [refreshTest]: this model does not
  /// poll on a timer, so nothing happens behind the screen.
  Future<NotifyTestResult> sendTest({String? webhookId}) async {
    final client = _client;
    if (client == null) {
      final run = NotifyTestResult(
        sent: webhookId == null ? _webhooks.length : 1,
        targets: [
          for (final webhook in _webhooks)
            if (webhookId == null || webhook.id == webhookId)
              NotifyTestTarget(
                webhookID: webhook.id,
                state: NotifyTestState.notifyTestQueued,
              ),
        ],
      );
      _test = run;
      replaceItems(_rows());
      return run;
    }
    _test = await client.testNotifications(webhookId: webhookId);
    replaceItems(_rows());
    return _readBack();
  }

  /// Reads the last test run again: the answer for a target that had not
  /// reached the receiver when the test was sent.
  Future<NotifyTestResult> refreshTest() => _readBack();

  Future<NotifyTestResult> _readBack() async {
    final client = _client;
    final current = _test;
    if (client == null || current == null || current.id == null) {
      return current ?? const NotifyTestResult(sent: 0);
    }
    try {
      _test = await client.notificationTest(current.id!);
    } on BridgeFailure catch (failure) {
      if (failure.status != 404) rethrow;
      // The bridge no longer holds the run: the screen keeps the last answer
      // it has and says so, rather than inventing a new one.
      rethrow;
    }
    replaceItems(_rows());
    return _test!;
  }

  /// Puts the bridge's answer in place of what this model held.
  void _adopt(NotifyConfig config) {
    _webhooks = config.webhooks;
    _revision = config.revision ?? _revision + 1;
  }

  /// The whole list as the bridge takes it, with [item] written in and every
  /// other destination untouched.
  List<NotifyWebhook> _wireListWith(NotifyRow item) {
    final wire = NotifyWebhook(
      id: item.id,
      url: item.url.trim(),
      secretRef: item.secretRef,
      events: List.of(item.events),
    );
    final out = <NotifyWebhook>[];
    var written = false;
    for (final webhook in _webhooks) {
      if (!item.isNew && webhook.id == item.id) {
        out.add(wire);
        written = true;
      } else {
        out.add(webhook);
      }
    }
    if (!written) out.add(wire);
    return out;
  }

  /// Whether the bridge holds a value at [ref]: true or false once the
  /// secrets backend has answered, unknown when it did not. This is all the
  /// Studio may say about a secret — never the value.
  NotifySecretState secretStateFor(String? ref) {
    if (ref == null || ref.isEmpty) return NotifySecretState.unsigned;
    final refs = _secretRefs;
    if (refs == null) return NotifySecretState.unknown;
    return refs.contains(ref)
        ? NotifySecretState.configured
        : NotifySecretState.missing;
  }

  NotifyRow _rowFor(NotifyWebhook webhook) => NotifyRow(
    id: webhook.id,
    url: webhook.url,
    events: List.of(webhook.events),
    secretRef: webhook.secretRef,
    secret: secretStateFor(webhook.secretRef),
    test: _testOf(webhook.id),
  );

  /// The last test's outcome for one destination, if it was a target.
  NotifyTestTarget? _testOf(String webhookId) {
    for (final target in _test?.targets ?? const <NotifyTestTarget>[]) {
      if (target.webhookID == webhookId) return target;
    }
    return null;
  }

  List<NotifyRow> _rows() => [
    for (final webhook in _webhooks) _rowFor(webhook),
  ];
}

extension<T> on Iterable<T> {
  T? elementAtOrNull(int index) {
    if (index < 0) return null;
    var i = 0;
    for (final value in this) {
      if (i++ == index) return value;
    }
    return null;
  }
}
