import 'package:flutter/foundation.dart';

import 'marshal_reference.dart';

/// Something a person asked Marshal about from elsewhere in the Studio.
@immutable
class MarshalAsk {
  const MarshalAsk({required this.text, required this.reference});

  /// What the composer opens with. It is text, never a send.
  final String text;
  final MarshalReference reference;
}

/// What *Ask Marshal* and *Discuss with Marshal* are bringing to a host's one
/// conversation (marshal-always-on D24).
///
/// An address carries an id and not prose, so what was asked about waits here
/// until the conversation takes it, once. Nothing here is sent.
class MarshalAsks extends ChangeNotifier {
  final _waiting = <String, List<MarshalAsk>>{};

  /// Leaves [ask] for [host]'s conversation.
  void add(String host, MarshalAsk ask) {
    (_waiting[host] ??= []).add(ask);
    notifyListeners();
  }

  /// Hands over what waits for [host], in the order it was asked.
  List<MarshalAsk> take(String host) => _waiting.remove(host) ?? const [];
}
