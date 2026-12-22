import 'package:flutter/foundation.dart' show VoidCallback;

import 'seen_watch.dart';

// A desktop has one window: it is always in front, and no other window writes
// its store, so the watch reports foreground and drops its callbacks.

/// The desktop's watch: always foreground, with no store events.
class IoSeenWatch implements SeenWatch {
  const IoSeenWatch();

  @override
  bool get foreground => true;

  @override
  set storeChanged(VoidCallback? on) {}

  @override
  set foregroundChanged(VoidCallback? on) {}

  @override
  void dispose() {}
}

/// The desktop's watch over [key].
SeenWatch openSeenWatch(String key) => const IoSeenWatch();
