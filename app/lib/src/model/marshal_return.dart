// The sources stay private and are named for what they answer, so they cannot
// be initializing formals: Dart has no private named parameter.
// ignore_for_file: prefer_initializing_formals

import 'dart:convert';

import 'package:flutter/foundation.dart';

import 'place.dart';
import 'threads_model.dart';

/// How long after the person left it a thread is still what they were doing.
const marshalReturnAfter = Duration(minutes: 30);

/// The preference the last Marshal page is kept under, as JSON.
const marshalLastKey = 'marshal-last';

/// The last page the Marshal page showed on this device, and when the person
/// was last on it.
@immutable
class MarshalLast {
  const MarshalLast({required this.place, required this.at});

  /// A thread, Factory watch on a host, or a new thread.
  final Place place;

  /// When the person was last on it.
  final DateTime at;
}

/// Decides what the Marshal page opens on (marshal-page P1 to P4): the last
/// thread if it is recent, and a new thread otherwise. Nothing else knows the
/// rule.
class MarshalReturn {
  MarshalReturn({
    required ThreadsModel threads,
    required DateTime Function() now,
    String? Function(String key)? read,
    void Function(String key, String value)? write,
  }) : _threads = threads,
       _now = now,
       _read = read,
       _write = write;

  final ThreadsModel _threads;
  final DateTime Function() _now;
  final String? Function(String key)? _read;
  final void Function(String key, String value)? _write;

  MarshalLast? _last;
  bool _loaded = false;

  /// Remembers that [place] is on screen now. A place outside Marshal, an old
  /// conversation, a draft and the list itself are not remembered; a thread's
  /// documents page is remembered as that thread.
  void seen(Place place) {
    final MarshalLast next;
    final at = _now();
    if (place.kind != PlaceKind.marshal || place.threadList) return;
    if (place.draft != null) return;
    final talk = place.talk;
    if (talk == '') {
      next = MarshalLast(place: const Place.talk(), at: at);
    } else if (talk != null) {
      final host = place.host;
      if (host == null || host.isEmpty) return;
      next = MarshalLast(
        place: Place.talk(host: host, id: talk),
        at: at,
      );
    } else {
      // Factory watch on a host, or the bare place and an old conversation,
      // which say nothing a return can open on.
      final host = place.host;
      if (place.id != null || host == null || host.isEmpty) return;
      next = MarshalLast(
        place: Place.marshal(host: host),
        at: at,
      );
    }
    _last = next;
    _loaded = true;
    _write?.call(marshalLastKey, _encode(next));
  }

  /// Where the bare place goes, or null while the threads that decide it are
  /// still being read.
  Place? destination() {
    final last = _load();
    if (last == null) return const Place.talk();
    final place = last.place;
    final now = _now();
    final fresh = now.difference(last.at) < marshalReturnAfter;
    final talk = place.talk;
    // A new thread.
    if (talk == '') return const Place.talk();
    // Factory watch: only the time the person left it counts, because it does
    // something all day.
    if (talk == null) return fresh ? place : const Place.talk();
    final threads = _threads;
    final host = place.host;
    final read = host != null && threads.read(host);
    // A thread that was read and is closed or missing. A thread whose host has
    // not answered yet is not missing: another host answering first must not
    // lose it.
    if (read) {
      final entry = threads.entry(host, talk);
      if (entry == null) return const Place.talk();
      if (entry.thread.state == ThreadState.threadClosed) {
        return const Place.talk();
      }
    }
    // A thread the person left less than 30 minutes ago, also while its host
    // has not answered.
    if (fresh) return place;
    // A thread whose host failed to answer: nothing more is known about it.
    if (host != null && threads.failures.containsKey(host)) {
      return const Place.talk();
    }
    // A thread whose host is still being read: ask again when it answers.
    if (host != null && threads.pending(host)) return null;
    final entry = threads.entry(host, talk);
    if (entry == null) return const Place.talk();
    // A thread that did something less than 30 minutes ago, or works now.
    if (entry.thread.state == ThreadState.threadWorking) return place;
    final activeAt = DateTime.tryParse(entry.thread.activeAt);
    if (activeAt != null && now.difference(activeAt) < marshalReturnAfter) {
      return place;
    }
    return const Place.talk();
  }

  MarshalLast? _load() {
    if (_loaded) return _last;
    _loaded = true;
    final raw = _read?.call(marshalLastKey);
    if (raw == null || raw.isEmpty) return null;
    try {
      final decoded = jsonDecode(raw);
      if (decoded is! Map) return null;
      final at = DateTime.tryParse(decoded['at'] as String? ?? '');
      if (at == null) return null;
      if (decoded['new'] == true) {
        return _last = MarshalLast(place: const Place.talk(), at: at);
      }
      final host = decoded['host'] as String?;
      if (host == null || host.isEmpty) return null;
      final thread = decoded['thread'] as String?;
      if (thread != null && thread.isNotEmpty) {
        return _last = MarshalLast(
          place: Place.talk(host: host, id: thread),
          at: at,
        );
      }
      return _last = MarshalLast(
        place: Place.marshal(host: host),
        at: at,
      );
    } catch (_) {
      // A value that cannot be read counts as none.
      return null;
    }
  }

  static String _encode(MarshalLast last) {
    final place = last.place;
    final talk = place.talk;
    return jsonEncode({
      if (place.host != null && place.host!.isNotEmpty) 'host': place.host,
      if (talk != null && talk.isNotEmpty) 'thread': talk,
      'new': talk == '',
      'at': last.at.toIso8601String(),
    });
  }
}
