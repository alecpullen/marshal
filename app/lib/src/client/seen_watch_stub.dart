import 'package:flutter/foundation.dart' show VoidCallback;

import 'seen_watch.dart';

// A build with no window surrounds: it reports foreground and drops its
// callbacks, so a test sees a watch with no events.

/// A build with no window of its own: always foreground, no events.
class StubSeenWatch implements SeenWatch {
  const StubSeenWatch();

  @override
  bool get foreground => true;

  @override
  set storeChanged(VoidCallback? on) {}

  @override
  set foregroundChanged(VoidCallback? on) {}

  @override
  void dispose() {}
}

/// The stub's watch over [key].
SeenWatch openSeenWatch(String key) => const StubSeenWatch();
