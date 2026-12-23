// The fields stay private, so the parameters cannot be initializing formals:
// Dart has no private named parameter.
// ignore_for_file: prefer_initializing_formals

import 'dart:async';
import 'dart:convert';

import 'package:flutter/foundation.dart';

import '../client/bridge_client.dart';
import '../client/contract.g.dart'
    show PushConfig, PushDevice, PushKey, PushRegistration, PushSubscription;
import '../client/push.dart';
import 'inbox_model.dart' show AskLink;
import 'place.dart';
import 'route_translation.dart';

// The phone's push across the hosts it reaches (docs/native-apps/design.md,
// D4; plan 4, tasks 2 and 3). The UnifiedPush adapter delivers a new
// endpoint and each message the daemon sent; this is what the app does with
// them: every host that held this device's subscription is updated to the new
// endpoint, each message becomes a notification in the channel of its event
// kind, and a tap opens the place the message's link names.

/// One host the phone reaches, as the push needs it: the name the person gave
/// it, the address its daemon publishes the web listener at, and the client
/// that reaches it there.
@immutable
class DevicePushHost {
  const DevicePushHost({
    required this.name,
    required this.url,
    required this.client,
  });

  final String name;

  /// The daemon's `[daemon] web_url`, which is also the origin every
  /// message's link is composed at (`web/bridge/notify.go`, `notifyURL`).
  final Uri url;

  final BridgeClient client;
}

/// The origin (`scheme://host[:port]`) of [url], or null when it is not an
/// HTTP or HTTPS address: a message's link and a host are compared by the
/// daemon they reach, never by the spelling of their paths.
String? originOf(Uri url) {
  if (url.scheme != 'http' && url.scheme != 'https') return null;
  if (url.host.isEmpty) return null;
  return url.origin;
}

/// The delivery a daemon's push message carries, or null when it cannot be
/// read: the connector could not decrypt it, the payload is not JSON, or a
/// field is missing. The daemon writes `{title, body, url, tag}`
/// (`web/bridge/webpush.go`, `pushPayload`).
PushDelivery? parsePushDelivery(List<int> content, {required bool decrypted}) {
  if (!decrypted) return null;
  final Object? decoded;
  try {
    decoded = jsonDecode(utf8.decode(content));
  } on FormatException {
    return null;
  }
  if (decoded is! Map) return null;
  final title = decoded['title'];
  final body = decoded['body'];
  final url = decoded['url'];
  final tag = decoded['tag'];
  if (title is! String || body is! String || url is! String || tag is! String) {
    return null;
  }
  var actions = const <String>[];
  final rawActions = decoded['actions'];
  if (rawActions is List && rawActions.length <= 2) {
    final parsed = <String>[];
    var valid = true;
    for (final action in rawActions) {
      if (action is String && action.trim().isNotEmpty) {
        parsed.add(action);
      } else {
        valid = false;
        break;
      }
    }
    if (valid) actions = parsed;
  }
  return PushDelivery(
    title: title,
    body: body,
    url: url,
    tag: tag,
    actions: actions,
  );
}

/// The place a tap opens (T9): the deck at the ask [link] names, or [place]
/// when it names none the deck can hold.
Place triagePlaceOf(Place place, Uri link) {
  final ask = AskLink.parse(link);
  if (ask != null &&
      (ask.kind == 'approval' || ask.kind == 'question') &&
      place.kind == PlaceKind.thread) {
    return Place.now(host: place.host, id: ask.requestID, show: 'triage');
  }
  final item = place.floorItem;
  if (item != null) {
    return Place.now(host: item.host, id: item.id, show: 'triage');
  }
  return place;
}

/// The host and place a notification opens, matched to a host the app knows.
@immutable
class PushLink {
  const PushLink({required this.host, required this.place});

  final String host;
  final Place place;

  @override
  bool operator ==(Object other) =>
      other is PushLink && other.host == host && other.place == place;

  @override
  int get hashCode => Object.hash(host, place);

  @override
  String toString() => 'PushLink($host, $place)';
}

/// The host and place [delivery]'s link names, or null when no host in
/// [hosts] reaches that origin — a host the app no longer knows — or when
/// the link names a place this build cannot open. Nothing is shown for a
/// null answer.
PushLink? linkOf(PushDelivery delivery, Iterable<DevicePushHost> hosts) {
  final uri = Uri.tryParse(delivery.url);
  if (uri == null) return null;
  final origin = originOf(uri);
  if (origin == null) return null;
  for (final host in hosts) {
    if (originOf(host.url) != origin) continue;
    final place = placeOfLink(host.url, uri);
    if (place == null) return null;
    return PushLink(host: host.name, place: _withKnownHost(place, host.name));
  }
  return null;
}

/// The place a notification link opens inside the daemon published at [base],
/// or null when the link names one this build cannot open.
Place? placeOfLink(Uri base, Uri link) {
  final path = _studioPath(base, link);
  final withQuery = link.hasQuery ? '$path?${link.query}' : path;
  final hash = link.hasFragment ? '#${link.fragment}' : '';
  final start = startPlace(path: withQuery, hash: hash);
  if (start.notice != null) return null;
  return start.place;
}

/// [link]'s path below the studio's base, which is where [base]'s daemon
/// mounts it: a daemon published at a subpath keeps to it, and `/` is the
/// root.
String _studioPath(Uri base, Uri link) {
  var root = base.path;
  while (root.endsWith('/')) {
    root = root.substring(0, root.length - 1);
  }
  final path = link.path.isEmpty ? '/' : link.path;
  if (root.isEmpty) return path;
  if (path == root) return '/';
  if (path.startsWith('$root/')) return path.substring(root.length);
  return path;
}

/// [place] on the host the message came from, when the place does not name
/// one of its own: a thread link written for the daemon's own host calls it
/// `local`, and a Floor item keeps its host in the query, where `local` is
/// this daemon's.
Place _withKnownHost(Place place, String host) {
  if (place.kind == PlaceKind.floor) {
    final item = place.floorItem;
    if (item != null && item.host == floorLocalHost) {
      return Place.floorWithItem(host, item.id);
    }
    return place.withHost(place.host ?? host);
  }
  final named = place.host;
  if (named == null || named == floorLocalHost) {
    return place.withHost(host);
  }
  return place;
}

/// The phone's push, wired at the app's start (native apps 4, tasks 2-3).
class DevicePush {
  DevicePush({
    required PushAdapter push,
    required Iterable<DevicePushHost> Function() hosts,
    required void Function(Place place) open,
    void Function(String host, String id, String label)? answer,
  }) : _push = push,
       _hosts = hosts,
       _open = open,
       _answer = answer;

  final PushAdapter _push;
  final Iterable<DevicePushHost> Function() _hosts;
  final void Function(Place place) _open;
  final void Function(String host, String id, String label)? _answer;

  bool _listening = false;

  /// Starts listening: the distributor's new endpoints and the daemon's
  /// messages, and the link of a notification that launched the app.
  ///
  /// [openOnTap] is false in the background engine the UnifiedPush
  /// connector starts for a message: a tap on that notification launches the
  /// app itself, and the app reads its link then.
  Future<void> install({bool openOnTap = true}) async {
    if (_listening) return;
    _listening = true;
    _push.listen(
      onEndpoint: replaceEndpoint,
      onMessage: receive,
      onTap: openTap,
    );
    await _push.check();
    if (!openOnTap) return;
    final tap = await _push.launchTap();
    if (tap != null && tap.payload.isNotEmpty) openTap(tap);
  }

  /// A new endpoint from the distributor replaces the subscription on every
  /// host that had one (native apps 4, task 2). A host whose device row is
  /// marked for renewal is made deliverable again by the same registration,
  /// which clears the mark; a host that no longer holds the remembered row
  /// forgets the ID.
  Future<void> replaceEndpoint(PushSubscriptionData subscription) async {
    final wire = PushSubscription(
      endpoint: subscription.endpoint,
      keys: PushKey(p256DH: subscription.p256dh, auth: subscription.auth),
    );
    for (final host in _hosts()) {
      final id = _push.deviceId(host.name);
      if (id == null) continue;
      final PushConfig config;
      try {
        config = await host.client.pushConfig();
      } catch (_) {
        // A host that did not answer keeps its row; the next new endpoint
        // renews it.
        continue;
      }
      PushDevice? held;
      for (final device in config.devices) {
        if (device.id == id) {
          held = device;
          break;
        }
      }
      if (held == null) {
        // The host no longer holds this device's subscription.
        _push.rememberDeviceId(host.name, null);
        continue;
      }
      try {
        await host.client.subscribePush(
          PushRegistration(
            id: id,
            subscription: wire,
            name: held.name,
            events: held.events,
          ),
        );
      } catch (_) {
        // A host that could not be told keeps its row, still marked for
        // renewal.
      }
    }
  }

  /// A message from the daemon: shown as a notification in the channel of
  /// its event kind, when the host it is for is one the app still knows. A
  /// message for a host the app no longer knows is dropped without showing
  /// anything.
  void receive(List<int> content, bool decrypted) {
    final delivery = parsePushDelivery(content, decrypted: decrypted);
    if (delivery == null) return;
    final link = linkOf(delivery, _hosts());
    if (link == null) return;
    unawaited(
      _push.show(
        delivery,
        channel: pushChannelOf(delivery.tag),
        group: link.host,
      ),
    );
  }

  /// A tap on a notification opens the host and place its link names, the
  /// way the Studio's place links open them, and answers a question whose
  /// button was pressed. A link for a host the app no longer knows, or one
  /// this build cannot open, is dropped.
  void openTap(PushTap tap) {
    final uri = Uri.tryParse(tap.payload);
    if (uri == null) return;
    final origin = originOf(uri);
    if (origin == null) return;
    final action = tap.action;
    for (final host in _hosts()) {
      if (originOf(host.url) != origin) continue;
      final place = placeOfLink(host.url, uri);
      if (place == null) return;
      final known = _withKnownHost(place, host.name);
      final target = triagePlaceOf(known, uri);
      _open(target);
      if (action == null || action.isEmpty) return;
      final link = AskLink.parse(uri);
      if (link != null && link.kind == 'question') {
        final answer = _answer;
        if (answer != null) {
          answer(target.host ?? host.name, link.requestID, action);
        }
      }
      return;
    }
  }
}
