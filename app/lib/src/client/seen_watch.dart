import 'package:flutter/foundation.dart' show VoidCallback;

import 'seen_watch_stub.dart'
    if (dart.library.js_interop) 'seen_watch_web.dart'
    if (dart.library.io) 'seen_watch_io.dart'
    as impl;

// The client seam the Floor's "Moved" bookkeeping watches through (spec B.4):
// whether this page is in front, and when another tab writes the store.
//
// Shaped like `preference_store.dart`: the browser keeps its listeners in the
// `_web` file, a desktop has one window and no store events in `_io`, and a
// test build has neither in `_stub`, so no browser API reaches `ui/` or the
// model and `test/boundary_test.dart` holds.

/// Whether the document is in front, and the two changes the model reacts to.
abstract interface class SeenWatch {
  /// Whether the document is in front: a look only runs while it is.
  bool get foreground;

  /// Called when another tab writes the store under this watch's key.
  set storeChanged(VoidCallback? on);

  /// Called when the document moves between front and behind.
  set foregroundChanged(VoidCallback? on);

  /// Drops every listener.
  void dispose();
}

/// This build's watch over [key] in the preference store.
SeenWatch openSeenWatch(String key) => impl.openSeenWatch(key);
